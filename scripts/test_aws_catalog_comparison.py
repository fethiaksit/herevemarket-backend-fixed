import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import io
import contextlib

SPEC = importlib.util.spec_from_file_location("audit", Path(__file__).with_name("aws_readonly_catalog_comparison.py"))
audit = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(audit)


class CatalogAuditTests(unittest.TestCase):
    def test_live_orchestrator_is_read_only_and_summary_omits_values(self):
        with tempfile.TemporaryDirectory() as root:
            env=Path(root)/'.env';env.write_text('MONGO_URI=mongodb://user:PRIVATE-PASSWORD@mongo/db\nDB_NAME=example\nJWT_SECRET=UNREAD-SECRET\n')
            def runner(args,**kwargs):
                if args[0]=='sudo':
                    self.assertIn('BEGIN READ ONLY',kwargs['input'])
                    self.assertIn("statement_timeout='15s'",kwargs['input'])
                    return subprocess.CompletedProcess(args,0,'[{"id":"1","barcode":"PRIVATE-BARCODE","sale_price":"10","stock":"1"}]','')
                self.assertNotIn('PRIVATE-PASSWORD',' '.join(args))
                self.assertIn('PRIVATE-PASSWORD',kwargs['input'])
                self.assertNotIn('UNREAD-SECRET',kwargs['input'])
                projected={'products':[{'id':'PRIVATE-ID','barcode':'PRIVATE-BARCODE','price':'10','stock':'1'}],'references':{'orders':['PRIVATE-ID'],'favorites':[]},'order_status_summary':[]}
                return subprocess.CompletedProcess(args,0,'AUDIT_JSON='+json.dumps(projected),'')
            report=audit.live_report(env,runner)
            summary=audit.report_summary(report)
            self.assertEqual(summary['counts']['matched'],1)
            self.assertFalse(summary['writes_performed'])
            self.assertNotIn('PRIVATE',json.dumps(summary))

    def test_optional_review_file_is_private_and_existing_file_is_preserved(self):
        report=audit.compare_catalogs([],[])
        with tempfile.TemporaryDirectory() as root:
            output=Path(root)/'review.json'
            with patch.object(audit,'live_report',return_value=report),patch.object(sys,'argv',['audit','--report-file',str(output)]),contextlib.redirect_stdout(io.StringIO()),contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(audit.main(),0)
                self.assertEqual(output.stat().st_mode & 0o777,0o600)
                before=output.read_bytes()
                self.assertEqual(audit.main(),1)
                self.assertEqual(output.read_bytes(),before)

    def test_unique_string_barcode_matches_and_prices_use_decimal(self):
        report = audit.compare_catalogs(
            [{"id": 7, "barcode": "00123", "sale_price": "0.30", "stock": "4.00", "image_url": "a"}],
            [{"_id": {"$oid": "old"}, "barcode": "00123", "price": "0.3", "stock": 3, "imagePath": "b"}],
            {"orders": ["old", "missing"], "favorites": ["old"]},
        )
        self.assertEqual(report["mappings"], [{"mongo_id": "old", "erp_id": "7", "barcode": "00123"}])
        self.assertEqual(report["differences"]["price"], [])
        self.assertEqual(len(report["differences"]["stock"]), 1)
        self.assertEqual(len(report["differences"]["image"]), 1)
        self.assertEqual(report["references"]["orders"], {"total": 2, "mapped": 1, "unmapped": 1})

    def test_duplicates_blanks_and_numeric_barcodes_are_not_automatically_matched(self):
        report = audit.compare_catalogs(
            [{"id": 1, "barcode": "00"}, {"id": 2, "barcode": "00"}, {"id": 3, "barcode": ""}, {"id": 4, "barcode": 12}],
            [{"id": "a", "barcode": "00"}, {"id": "b", "barcode": "12"}, {"id": "c", "barcode": ""}],
        )
        self.assertEqual(report["mappings"], [])
        self.assertEqual(report["erp"]["duplicate_barcodes"], {"00": ["1", "2"]})
        self.assertEqual(report["erp"]["invalid_barcode_ids"], ["3", "4"])
        self.assertEqual(len(report["unmatched"]["mongo_ids"]), 3)

    def test_missing_nonfinite_and_fractional_prices_are_reported(self):
        report = audit.compare_catalogs(
            [{"id": 1, "barcode": "a", "sale_price": "NaN"}, {"id": 2, "barcode": "b", "sale_price": "1.005"}],
            [{"id": "x", "barcode": "a", "price": "10"}, {"id": "y", "barcode": "b", "price": "10"}],
        )
        self.assertEqual(report["erp"]["invalid_price_ids"], ["1", "2"])
        self.assertEqual(len(report["differences"]["unknown_stock"]), 2)

    def test_duplicate_or_missing_ids_fail_instead_of_generating_false_mapping(self):
        for erp in [[{"barcode": "a"}], [{"id": 1}, {"id": 1}]]:
            with self.assertRaises(ValueError):
                audit.compare_catalogs(erp, [])

    def test_cli_reads_extended_json_lines_and_does_not_change_inputs(self):
        with tempfile.TemporaryDirectory() as root:
            erp = Path(root) / "erp.json"
            mongo = Path(root) / "mongo.jsonl"
            erp.write_text('[{"id":1,"barcode":"01","sale_price":0.30,"stock":0}]')
            mongo.write_text('{"_id":{"$oid":"abc"},"barcode":"01","price":{"$numberDecimal":"0.30"},"stock":0}\n')
            before = (erp.read_bytes(), mongo.read_bytes())
            result = subprocess.run([sys.executable, str(Path(__file__).with_name("aws_readonly_catalog_comparison.py")), "--erp-products", str(erp), "--mongo-products", str(mongo)], capture_output=True, text=True, check=True)
            report = json.loads(result.stdout)
            self.assertEqual(report["counts"]["matched"], 1)
            self.assertEqual(before, (erp.read_bytes(), mongo.read_bytes()))


if __name__ == "__main__":
    unittest.main()
