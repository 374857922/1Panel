import importlib.util
import json
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch, MagicMock

spec=importlib.util.spec_from_file_location("runner",Path(__file__).with_name("fleet-updater-runner.py"))
runner=importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)

class RunnerTest(unittest.TestCase):
    def exercise(self,fail=False,rollback_fail=False):
        with tempfile.TemporaryDirectory() as folder:
            root=Path(folder).resolve()
            cfg={"role":"agent","baseDir":root,"workDir":root,"cacheDir":root,"publicKeyFile":root/"key","initialVersion":"v0.1.0-fleet-beta.2"}
            path=root/"job.json"
            job={"id":"job","digest":"a"*64,"createdAt":int(time.time()),"state":"queued"}
            snap=MagicMock()
            tx=MagicMock()
            tx.verify_staged_bundle.return_value=(None,None,{"1panel-agent":{"sha256":"x"},"fleet-agent":{"sha256":"y"}})
            tx.verify_snapshot_manifest.return_value=(None,None,None,{"1panel-agent":{"sha256":"oldx"},"fleet-agent":{"sha256":"oldy"}})
            if rollback_fail: tx.rollback_upgrade.side_effect=OSError()
            service=lambda unit: {"LoadState":"not-found"} if unit=="1panel-core.service" else {"LoadState":"loaded","ActiveState":"active"}
            proc=MagicMock(stdout=json.dumps({"version":"v0.1.0-fleet-beta.3","revision":"b"*40}))
            with patch.object(runner,"service_state",side_effect=service),patch.object(runner,"secure"),patch.object(runner,"stop_services"),patch.object(runner,"start_services"),patch.object(runner,"require_stopped"),patch.object(runner,"health",side_effect=[RuntimeError(),None] if fail else None),patch.object(runner.subprocess,"run",return_value=proc),patch.object(runner.os.path,"lexists",return_value=False):
                runner.run_one(cfg,path,job,snap,tx)
            result=json.loads(path.read_text())
            self.assertEqual(result["state"],"unknown" if rollback_fail else "rolled_back" if fail else "confirmed")
            self.assertEqual(tx.apply_upgrade.call_count,1)
            self.assertEqual(tx.rollback_upgrade.call_count,1 if fail else 0)
            self.assertEqual((root/"installed.json").exists(),not fail)
    def test_success(self): self.exercise()
    def test_health_failure_rollback(self): self.exercise(True)
    def test_failed_rollback_unknown(self): self.exercise(True,True)
    def test_versions(self):
        self.assertGreater(runner.version_key("v0.1.0-fleet-beta.10"),runner.version_key("v0.1.0-fleet-beta.2"))
        with self.assertRaises(ValueError): runner.version_key("v2.0.0")
