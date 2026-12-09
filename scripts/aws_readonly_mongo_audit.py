#!/usr/bin/env python3
"""Read Mongo catalog schema types/reference counts; no writes or customer fields.

Run on the EC2 host. Credentials stay in memory and Docker stdin, never argv.
The existing Mongo test container provides mongosh; it is not reconfigured.
"""
import argparse
import json
from pathlib import Path
import shlex
import subprocess
import sys

READ_ONLY_JS = r'''
const names=d.getCollectionNames();
const out={database:d.getName(),collections:names,counts:{}};
for(const n of ['products','categories','orders','users','refresh_tokens','refreshTokens'])
 if(names.includes(n)) out.counts[n]=d.getCollection(n).countDocuments({}, {maxTimeMS:15000});
out.productTypes=d.products.aggregate([{$group:{_id:{id:{$type:'$_id'},barcode:{$type:'$barcode'},price:{$type:'$price'},stock:{$type:'$stock'},category:{$type:'$category'},active:{$type:'$isActive'}},count:{$sum:1}}}],{maxTimeMS:15000}).toArray();
out.duplicateBarcodeGroups=d.products.aggregate([{$match:{barcode:{$type:'string',$ne:''}}},{$group:{_id:'$barcode',n:{$sum:1}}},{$match:{n:{$gt:1}}},{$count:'groups'}],{maxTimeMS:15000}).toArray();
out.orderProductReferenceTypes=d.orders.aggregate([{$unwind:'$items'},{$group:{_id:{$type:'$items.productId'},count:{$sum:1}}}],{maxTimeMS:15000}).toArray();
out.favoriteReferenceTypes=d.users.aggregate([{$unwind:'$favorites'},{$group:{_id:{$type:'$favorites'},count:{$sum:1}}}],{maxTimeMS:15000}).toArray();
print('AUDIT_JSON='+JSON.stringify(out));
'''


def read_connection(path):
    env = {}
    for line in Path(path).read_text().splitlines():
        line = line.strip()
        if line.startswith('export '):
            line = line[7:]
        if '=' not in line or line.startswith('#'):
            continue
        key, value = line.split('=', 1)
        if key.strip() in ('MONGO_URI', 'DB_NAME'):
            parts = shlex.split(value, comments=True)
            env[key.strip()] = parts[0] if parts else ''
    if not env.get('MONGO_URI'):
        raise RuntimeError('MONGO_URI bulunamadı; bağlantı kurulmadı.')
    return env['MONGO_URI'], env.get('DB_NAME') or 'heremarket'


def run_audit(env_file, container, runner=subprocess.run):
    try:
        uri, database = read_connection(env_file)
        program = 'try { const c=new Mongo(' + json.dumps(uri) + '); const d=c.getDB(' + json.dumps(database) + ');' + READ_ONLY_JS
        program += "} catch(e) { print('AUDIT_JSON='+JSON.stringify({auditFailed:true,code:typeof e.code==='number'?e.code:null})); }"
        result = runner(['docker', 'exec', '-i', container, 'mongosh', '--quiet', '--nodb', '--file', '/dev/stdin'], input=program, text=True, capture_output=True, timeout=90)
        lines = [line[len('AUDIT_JSON='):] for line in result.stdout.splitlines() if line.startswith('AUDIT_JSON=')]
        if result.returncode or len(lines) != 1:
            raise RuntimeError('Mongo audit tamamlanamadı; bağlantı hata ayrıntıları gizlendi.')
        summary = json.loads(lines[0])
        if not isinstance(summary, dict):
            raise RuntimeError('Mongo audit yanıtı doğrulanamadı.')
        return summary
    except (OSError, ValueError, subprocess.SubprocessError):
        raise RuntimeError('Mongo audit çalıştırılamadı; hassas hata ayrıntıları gizlendi.') from None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--env-file', default='/home/ubuntu/herevemarket-backend/.env')
    parser.add_argument('--mongo-container', default='herevemarket-mongo-test')
    args = parser.parse_args()
    try:
        summary = run_audit(args.env_file, args.mongo_container)
    except RuntimeError as error:
        print(str(error), file=sys.stderr)
        return 1
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 2 if summary.get('auditFailed') else 0


if __name__ == '__main__':
    raise SystemExit(main())
