import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest

spec=importlib.util.spec_from_file_location("mongo_audit",Path(__file__).with_name("aws_readonly_mongo_audit.py"))
audit=importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)

class MongoAuditTests(unittest.TestCase):
    def test_credentials_use_stdin_and_interpreter_runs_as_file(self):
        with tempfile.TemporaryDirectory() as root:
            env=Path(root)/'.env'
            env.write_text('MONGO_URI="mongodb://user:PRIVATE-PASSWORD@localhost/db"\nDB_NAME=example\nJWT_SECRET=not-read\n')
            def run(args,**kwargs):
                self.assertNotIn('PRIVATE-PASSWORD',' '.join(args))
                self.assertIn('--file',args)
                self.assertIn('/dev/stdin',args)
                self.assertIn('PRIVATE-PASSWORD',kwargs['input'])
                self.assertNotIn('not-read',kwargs['input'])
                self.assertNotIn('insertOne',kwargs['input'])
                return subprocess.CompletedProcess(args,0,'AUDIT_JSON={"database":"example","counts":{"products":2}}\n','')
            self.assertEqual(audit.run_audit(env,'test-container',run)['counts']['products'],2)

    def test_connection_errors_never_include_raw_stdout_stderr_or_uri(self):
        with tempfile.TemporaryDirectory() as root:
            env=Path(root)/'.env';env.write_text('MONGO_URI=mongodb://PRIVATE-PASSWORD@localhost/db\n')
            def run(args,**kwargs):return subprocess.CompletedProcess(args,1,'PRIVATE-PASSWORD','PRIVATE-PASSWORD')
            with self.assertRaises(RuntimeError) as caught:audit.run_audit(env,'test-container',run)
            self.assertNotIn('PRIVATE-PASSWORD',str(caught.exception))

if __name__=='__main__':unittest.main()
