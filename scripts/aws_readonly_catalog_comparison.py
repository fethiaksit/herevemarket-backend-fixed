#!/usr/bin/env python3
# Comparison core mirrored from herevemarket-client cd0fc52 scripts/erp_catalog_audit.py.
# Standalone distribution avoids asking an EC2 operator to paste programs or secrets.
"""Read-only comparison of projected catalog exports; never connects to a database.

ERP input: JSON array/JSONL with id, barcode, sale_price, computed stock, image_url.
Mongo input: JSON array/JSONL with _id/id, barcode, price, stock, imagePath/imageUrl.
Optional reference input: {"orders": [product_id, ...], "favorites": [product_id, ...]}.
Export references only, never whole customer/order documents or credentials.
"""

import argparse
from collections import defaultdict
from decimal import Decimal, InvalidOperation
import json
from pathlib import Path
import sys


def load_json(path, records=False):
    text = Path(path).read_text(encoding="utf-8")
    try:
        value = json.loads(text, parse_float=Decimal)
        return [value] if records and isinstance(value, dict) else value
    except json.JSONDecodeError:
        return [json.loads(line, parse_float=Decimal) for line in text.splitlines() if line.strip()]


def scalar(value):
    if isinstance(value, dict):
        for key in ("$oid", "$numberDecimal", "$numberLong", "$numberInt"):
            if key in value:
                return value[key]
    return value


def amount(value):
    value = scalar(value)
    if value is None or isinstance(value, bool):
        return None
    try:
        result = Decimal(str(value))
        return result if result.is_finite() else None
    except (ValueError, InvalidOperation):
        return None


def index_products(rows, price_field):
    if not isinstance(rows, list):
        raise ValueError("product export must be an array or JSONL")
    products, barcodes = {}, defaultdict(list)
    invalid_barcodes, invalid_prices = [], []
    for row in rows:
        if not isinstance(row, dict):
            raise ValueError("each product must be an object")
        raw_id = scalar(row.get("id", row.get("_id")))
        if raw_id is None or isinstance(raw_id, (dict, list, bool)) or not str(raw_id).strip():
            raise ValueError("missing or invalid product ID")
        product_id = str(raw_id)
        if product_id in products:
            raise ValueError("duplicate product ID: " + product_id)
        products[product_id] = row
        barcode = row.get("barcode")
        if not isinstance(barcode, str) or not barcode.strip():
            invalid_barcodes.append(product_id)
        else:
            barcodes[barcode.strip()].append(product_id)
        price = amount(row.get(price_field))
        try:
            valid_price = price is not None and 0 < price <= Decimal("9999999999.99") and price * 100 == (price * 100).to_integral_value()
        except InvalidOperation:
            valid_price = False
        if not valid_price:
            invalid_prices.append(product_id)
    summary = {
        "count": len(products),
        "invalid_barcode_ids": sorted(invalid_barcodes),
        "invalid_price_ids": sorted(invalid_prices),
        "duplicate_barcodes": {b: sorted(ids) for b, ids in sorted(barcodes.items()) if len(ids) > 1},
    }
    return products, barcodes, summary


def compare_catalogs(erp_rows, mongo_rows, references=None):
    erp, erp_barcodes, erp_summary = index_products(erp_rows, "sale_price")
    mongo, mongo_barcodes, mongo_summary = index_products(mongo_rows, "price")
    mappings = []
    differences = {"price": [], "stock": [], "image": [], "unknown_stock": []}
    for barcode in sorted(erp_barcodes.keys() & mongo_barcodes.keys()):
        if len(erp_barcodes[barcode]) != 1 or len(mongo_barcodes[barcode]) != 1:
            continue
        erp_id, mongo_id = erp_barcodes[barcode][0], mongo_barcodes[barcode][0]
        mapping = {"mongo_id": mongo_id, "erp_id": erp_id, "barcode": barcode}
        mappings.append(mapping)
        a, b = erp[erp_id], mongo[mongo_id]
        # Never default an absent/broken price or stock to zero.
        p, q = amount(a.get("sale_price")), amount(b.get("price"))
        if p is None or q is None or p != q:
            differences["price"].append(dict(mapping))
        p, q = amount(a.get("stock")), amount(b.get("stock"))
        if p is None or q is None:
            differences["unknown_stock"].append(dict(mapping))
        elif p != q:
            differences["stock"].append(dict(mapping))
        if (a.get("image_url") or "") != (b.get("imagePath") or b.get("imageUrl") or ""):
            differences["image"].append(dict(mapping))
    matched_erp = {m["erp_id"] for m in mappings}
    matched_mongo = {m["mongo_id"] for m in mappings}
    reference_report = {}
    if references is not None:
        if not isinstance(references, dict) or set(references) - {"orders", "favorites"}:
            raise ValueError("references must contain only projected orders/favorites product ID arrays")
        for kind in ("orders", "favorites"):
            ids = references.get(kind, [])
            if not isinstance(ids, list) or any(isinstance(scalar(i), (dict, list)) for i in ids):
                raise ValueError("reference arrays must contain product IDs only")
            mapped = sum(str(scalar(i)) in matched_mongo for i in ids)
            reference_report[kind] = {"total": len(ids), "mapped": mapped, "unmapped": len(ids) - mapped}
    return {
        "mode": "dry-run", "writes_performed": False,
        "counts": {"erp": len(erp), "mongo": len(mongo), "matched": len(mappings)},
        "erp": erp_summary, "mongo": mongo_summary,
        "mappings": mappings, "differences": differences,
        "unmatched": {"erp_ids": sorted(erp.keys() - matched_erp), "mongo_ids": sorted(mongo.keys() - matched_mongo)},
        "references": reference_report,
    }


def export_main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--erp-products", required=True)
    parser.add_argument("--mongo-products", required=True)
    parser.add_argument("--references")
    args = parser.parse_args()
    try:
        report = compare_catalogs(load_json(args.erp_products, records=True), load_json(args.mongo_products, records=True), load_json(args.references) if args.references else None)
    except (ValueError, OSError) as error:
        print("Audit failed: " + str(error), file=sys.stderr)
        return 1
    json.dump(report, sys.stdout, ensure_ascii=False, indent=2, allow_nan=False)
    print()
    return 0



import os
import shlex
import subprocess
import hashlib

PG_QUERY = """
BEGIN READ ONLY;
SET LOCAL statement_timeout='15s';
SELECT COALESCE(json_agg(t),'[]'::json) FROM (
 SELECT p.id::text AS id,p.barcode,p.sale_price::text AS sale_price,p.image_url,
 COALESCE((SELECT SUM(CASE WHEN type IN ('in','correction') THEN quantity WHEN type IN ('out','waste') THEN -quantity ELSE 0 END) FROM stock_movements WHERE product_id=p.id),0)::text AS stock
 FROM products p ORDER BY p.id LIMIT 20001
) t;
ROLLBACK;
"""

MONGO_PROJECTION = r'''
const products=d.products.aggregate([{$project:{_id:0,id:{$toString:'$_id'},barcode:1,price:{$convert:{input:'$price',to:'string',onError:null,onNull:null}},stock:{$convert:{input:'$stock',to:'string',onError:null,onNull:null}},imagePath:1,imageUrl:1}},{$limit:20001}],{maxTimeMS:15000}).toArray();
const orders=d.orders.aggregate([{$unwind:'$items'},{$project:{_id:0,id:{$convert:{input:'$items.productId',to:'string',onError:null,onNull:null}}}},{$limit:100001}],{maxTimeMS:15000}).toArray().map(x=>x.id);
const favorites=d.users.aggregate([{$unwind:'$favorites'},{$project:{_id:0,id:{$convert:{input:'$favorites',to:'string',onError:null,onNull:null}}}},{$limit:100001}],{maxTimeMS:15000}).toArray().map(x=>x.id);
const statuses=['pending','approved','confirmed','preparing','ready','out_for_delivery','delivered','cancelled'];
const order_status_summary=d.orders.aggregate([{$group:{_id:{status:{$cond:[{$in:['$status',statuses]},'$status','other']},central:{$eq:[{$type:'$erpOrderId'},'string']}},count:{$sum:1}}}],{maxTimeMS:15000}).toArray();
print('AUDIT_JSON='+JSON.stringify({products,references:{orders,favorites},order_status_summary}));
'''


def read_mongo_connection(path):
    values = {}
    for line in Path(path).read_text().splitlines():
        line = line.strip()
        if line.startswith('export '):
            line = line[7:]
        if '=' not in line or line.startswith('#'):
            continue
        key, raw = line.split('=', 1)
        if key.strip() in ('MONGO_URI', 'DB_NAME'):
            parts = shlex.split(raw, comments=True)
            values[key.strip()] = parts[0] if parts else ''
    if not values.get('MONGO_URI'):
        raise RuntimeError('Mongo connection is not configured')
    return values['MONGO_URI'], values.get('DB_NAME') or 'heremarket'


def live_report(env_file, runner=subprocess.run):
    # Fixed database and READ ONLY transaction: no caller-supplied SQL or DB target.
    pg = runner(['sudo', '-n', '-u', 'postgres', 'psql', '-X', '-qAt', '-d', 'market_erp', '-v', 'ON_ERROR_STOP=1'], input=PG_QUERY, capture_output=True, text=True, timeout=25)
    if pg.returncode:
        raise RuntimeError('PostgreSQL read-only audit failed; error detail suppressed')
    erp = json.loads(pg.stdout)
    uri, database = read_mongo_connection(env_file)
    program = 'try { const c=new Mongo('+json.dumps(uri)+');const d=c.getDB('+json.dumps(database)+');'+MONGO_PROJECTION+"}catch(e){print('AUDIT_JSON='+JSON.stringify({audit_failed:true}));}"
    mongo = runner(['docker', 'exec', '-i', 'herevemarket-mongo-test', 'mongosh', '--quiet', '--nodb', '--file', '/dev/stdin'], input=program, capture_output=True, text=True, timeout=75)
    rows = [line[len('AUDIT_JSON='):] for line in mongo.stdout.splitlines() if line.startswith('AUDIT_JSON=')]
    if mongo.returncode or len(rows)!=1:
        raise RuntimeError('Mongo read-only audit failed; error detail suppressed')
    projected = json.loads(rows[0])
    if projected.get('audit_failed'):
        raise RuntimeError('Mongo read-only audit failed; error detail suppressed')
    if len(erp)>20000 or len(projected['products'])>20000 or any(len(v)>100000 for v in projected['references'].values()):
        raise RuntimeError('Audit safety limit exceeded; no truncated comparison returned')
    report = compare_catalogs(erp,projected['products'],projected['references'])
    report['order_status_summary'] = projected['order_status_summary']
    report['mappings_reviewed'] = False
    report['stock_basis'] = 'physical movement sums, before central reservations activation'
    return report


def report_summary(report):
    encoded = json.dumps(report,ensure_ascii=False,sort_keys=True,allow_nan=False).encode()
    return {'mode':'read-only dry-run','writes_performed':False,'mappings_reviewed':False,
            'counts':report['counts'],
            'barcode_issues':{side:{'invalid':len(report[side]['invalid_barcode_ids']),'duplicate_groups':len(report[side]['duplicate_barcodes'])} for side in ('erp','mongo')},
            'invalid_prices':{side:len(report[side]['invalid_price_ids']) for side in ('erp','mongo')},
            'differences':{key:len(value) for key,value in report['differences'].items()},
            'unmatched':{key:len(value) for key,value in report['unmatched'].items()},
            'references':report['references'],'order_status_summary':report.get('order_status_summary',[]),
            'report_sha256':hashlib.sha256(encoded).hexdigest()}


def main():
    if '--erp-products' in sys.argv:
        return export_main()
    parser=argparse.ArgumentParser(description='Compare production catalog projections in memory; never writes a database or reads customer payloads.')
    parser.add_argument('--env-file',default='/home/ubuntu/herevemarket-backend/.env')
    parser.add_argument('--report-file',help='Optional NEW mode0600 catalog-only review file; existing files are never overwritten')
    args=parser.parse_args()
    try:
        report=live_report(args.env_file)
        summary=report_summary(report)
        if args.report_file:
            fd=os.open(args.report_file,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
            with os.fdopen(fd,'w') as out:
                json.dump(report,out,ensure_ascii=False,indent=2,allow_nan=False)
            summary['local_review_file_created']=True
        print(json.dumps(summary,ensure_ascii=False,indent=2))
        return 0
    except (OSError,ValueError,RuntimeError,subprocess.SubprocessError):
        print('Catalog comparison could not complete; credentials and detailed errors suppressed.',file=sys.stderr)
        return 1


if __name__=='__main__':
    raise SystemExit(main())

