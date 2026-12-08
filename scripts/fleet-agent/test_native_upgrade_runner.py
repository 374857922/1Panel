import importlib.util
import json
import os
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch, MagicMock

spec=importlib.util.spec_from_file_location("runner",Path(__file__).with_name("fleet-updater-runner.py"))
runner=importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)

class DataPathPolicyTest(unittest.TestCase):
    @unittest.skipUnless(os.geteuid()==0, "root ownership fixture")
    def test_explicit_owner_and_inode_guard(self):
        with tempfile.TemporaryDirectory(dir="/root") as folder:
            base=Path(folder)/"data"
            db=base/"1panel"/"db"
            db.mkdir(parents=True)
            item=db/"agent.db"
            item.write_bytes(b"fixture")
            os.chown(base, 12345, 12345)
            with self.assertRaisesRegex(ValueError,"ownership"):
                runner.validate_data_path(base,item,file=True)
            self.assertEqual(runner.validate_data_path(base,item,12345,file=True).st_uid,0)
            with self.assertRaisesRegex(ValueError,"ownership"):
                runner.validate_data_path(base,item,12346,file=True)
            cfg={"baseDir":base,"trustedBaseOwner":12345}
            runner.check_data_tree(cfg)
            db.rename(db.with_name("db-old"))
            db.mkdir()
            with self.assertRaisesRegex(ValueError,"identity changed"):
                runner.check_data_tree(cfg)
            db.rmdir()
            db.with_name("db-old").rename(db)
            (db/"link.db").symlink_to(item)
            with self.assertRaises(ValueError):
                runner.check_data_tree(cfg)
            (db/"link.db").unlink()
            os.chmod(base,0o777)
            with self.assertRaisesRegex(ValueError,"writable"):
                runner.check_data_tree(cfg)
            os.chmod(base,0o755)
            os.chown(base,0,0)

class UpdaterRecoveryFenceTest(unittest.TestCase):
    def test_self_update_incomplete_blocks_runner(self):
        with tempfile.TemporaryDirectory() as folder:
            work=Path(folder)
            cfg={"workDir":work}
            runner.require_updater_generation_idle(cfg)
            receipt=work/"updater-self-update.json"
            with patch.object(runner,"read_json",side_effect=lambda p:json.loads(p.read_text())):
                for phase in ("prepared","applying","unknown","rolling_back"):
                    receipt.write_text(json.dumps({"state":phase}))
                    with self.assertRaisesRegex(ValueError,"interrupted updater"):
                        runner.require_updater_generation_idle(cfg)
                receipt.write_text(json.dumps({"state":"confirmed"}))
                runner.require_updater_generation_idle(cfg)

    def test_recovery_cannot_accept_new_directory_identity(self):
        cfg={"baseDir":Path("/mydata"),"trustedBaseOwner":1001}
        with patch.object(runner,"read_json",return_value={"baseDir":"/mydata","owner":1001,"identity":[[1,2]]}),patch.object(runner,"data_identity",return_value=[[1,3]]):
            with self.assertRaisesRegex(ValueError,"identity changed"):
                runner.recover_data_identity(cfg,Path("/root/work"))

class RunnerTest(unittest.TestCase):
    def exercise(self,fail=False,rollback_fail=False,migration_fail=False,commit_uncertain=False):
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
            original_json=runner.durable_json
            proc=MagicMock(stdout=json.dumps({"version":"v0.1.0-fleet-beta.3","revision":"b"*40}))
            with patch.object(runner,"service_state",side_effect=service),patch.object(runner,"secure"),patch.object(runner,"snapshot_catalog",return_value={}),patch.object(runner,"verify_live_catalog",side_effect=[ValueError("schema loss"),{}] if migration_fail else None,return_value={}),patch.object(runner,"stop_services"),patch.object(runner,"start_services"),patch.object(runner,"require_stopped"),patch.object(runner,"health",side_effect=[RuntimeError(),None] if fail else None),patch.object(runner.subprocess,"run",return_value=proc),patch.object(runner.os.path,"lexists",return_value=False):
                def publish(p,value):
                    if p.name=="migration-check.json": return
                    original_json(p,value)
                    if commit_uncertain and p.name=="installed.json": raise OSError("simulated fsync failure after rename")
                with patch.object(runner,"durable_json",side_effect=publish):
                    runner.run_one(cfg,path,job,snap,tx)
            result=json.loads(path.read_text())
            self.assertEqual(result["state"],"unknown" if rollback_fail or commit_uncertain else "rolled_back" if fail or migration_fail else "confirmed")
            self.assertEqual(tx.apply_upgrade.call_count,1)
            self.assertEqual(tx.rollback_upgrade.call_count,1 if fail or migration_fail else 0)
            self.assertEqual((root/"installed.json").exists(),not (fail or migration_fail))
    def test_success(self): self.exercise()
    def test_health_failure_rollback(self): self.exercise(True)
    def test_failed_rollback_unknown(self): self.exercise(True,True)
    def test_migration_failure_rolls_back(self): self.exercise(migration_fail=True)
    def test_uncertain_commit_never_rolls_back(self): self.exercise(commit_uncertain=True)
    def test_versions(self):
        self.assertGreater(runner.version_key("v0.1.0-fleet-beta.10"),runner.version_key("v0.1.0-fleet-beta.2"))
        with self.assertRaises(ValueError): runner.version_key("v2.0.0")

    def test_verified_rollout_sources(self):
        old = "v0.1.3-fleet-beta.4"
        bridge = "v0.1.4-fleet-beta.4"
        next_release = "v0.1.5-fleet-beta.4"
        runner.check_upgrade_path(old, bridge)
        runner.check_upgrade_path(bridge, next_release, [bridge])
        for current, target, sources in (
            (bridge, next_release, None), (old, next_release, [old]),
            (bridge, next_release, [bridge, bridge]), (next_release, bridge, [next_release]),
            (next_release, next_release, [next_release]), (bridge, next_release, [next_release]),
        ):
            with self.subTest(current=current, target=target, sources=sources), self.assertRaises(ValueError):
                runner.check_upgrade_path(current, target, sources)


class RecoveryTest(unittest.TestCase):
    def test_interrupted_rollback(self):
        with tempfile.TemporaryDirectory() as folder:
            root=Path(folder)
            job_id="01234567-89ab-4def-8123-456789abcdef"
            jobs=root/"jobs";jobs.mkdir()
            work=root/"work";work.mkdir()
            backup=work/job_id/"snapshot";backup.mkdir(parents=True)
            path=jobs/(job_id+".json")
            job={"id":job_id,"digest":"a"*64,"createdAt":int(time.time()),"state":"unknown","version":"v0.1.0-fleet-beta.4","revision":"b"*40}
            path.write_text(json.dumps(job))
            cfg={"role":"agent","jobDir":jobs,"workDir":work,"baseDir":root,"initialVersion":"v0.1.0-fleet-beta.3"}
            tx=MagicMock()
            tx.verify_snapshot_manifest.return_value=(None,None,None,{"1panel-agent":{"sha256":"oldx"},"fleet-agent":{"sha256":"oldy"}})
            with patch.object(runner,"read_json",side_effect=lambda p:json.loads(p.read_text())),patch.object(runner,"secure",side_effect=lambda p,**kw:p),patch.object(runner,"snapshot_catalog",return_value={}),patch.object(runner,"verify_live_catalog",return_value={}),patch.object(runner,"service_state",return_value={"LoadState":"not-found"}),patch.object(runner,"stop_services"),patch.object(runner,"start_services"),patch.object(runner,"require_stopped"),patch.object(runner,"health"):
                with self.assertRaises(ValueError): runner.recover_local(cfg,job_id,"rollback",False,tx)
                tx.rollback_upgrade.assert_not_called()
                ledger=work/"installed.json"
                ledger.write_text(json.dumps({"version":job["version"],"digest":job["digest"],"revision":job["revision"]}))
                with self.assertRaises(ValueError): runner.recover_local(cfg,job_id,"rollback",True,tx)
                tx.rollback_upgrade.assert_not_called()
                ledger.unlink()
                runner.recover_local(cfg,job_id,"rollback",True,tx)
                self.assertEqual(json.loads(path.read_text())["state"],"rolled_back")
                tx.rollback_upgrade.assert_called_once()


class CompatibilityTest(unittest.TestCase):
    def test_explicit_migration_edges(self):
        runner.check_upgrade_path("v0.1.0-fleet-beta.2","v0.1.0-fleet-beta.3")
        runner.check_upgrade_path("v0.1.0-fleet-beta.3","v0.1.0-fleet-beta.4")
        runner.check_upgrade_path("v0.1.0-fleet-beta.4","v0.1.1-fleet-beta.4")
        runner.check_upgrade_path("v0.1.1-fleet-beta.4","v0.1.2-fleet-beta.4")
        runner.check_upgrade_path("v0.1.2-fleet-beta.4","v0.1.3-fleet-beta.4")
        with self.assertRaises(ValueError): runner.check_upgrade_path("v0.1.0-fleet-beta.4","v0.1.2-fleet-beta.4")
        for a,b in [("v0.1.1-fleet-beta.4","v0.1.0-fleet-beta.4"),("v0.1.0-fleet-beta.3","v0.1.1-fleet-beta.4"),("v0.1.1-fleet-beta.4","v0.1.1-fleet-beta.4")]:
            with self.assertRaises(ValueError):
                runner.check_upgrade_path(a,b)
        for a,b in [("2","4"),("4","3"),("4","4"),("4","5")]:
            with self.assertRaises(ValueError):
                runner.check_upgrade_path("v0.1.0-fleet-beta."+a,"v0.1.0-fleet-beta."+b)


class HistoryRetentionTest(unittest.TestCase):
    def test_dry_run_and_protected_history(self):
        import uuid
        with tempfile.TemporaryDirectory() as folder:
            root=Path(folder).resolve()
            jobs=root/"jobs";jobs.mkdir()
            work=root/"work";work.mkdir()
            ids=[]
            for i in range(6):
                ident=str(uuid.uuid4());ids.append(ident)
                timestamp=int(time.time())-(60-i)*86400
                job={"id":ident,"digest":str(i)*64,"createdAt":timestamp,"updatedAt":timestamp,"state":"confirmed" if i==1 else "rejected"}
                (jobs/(ident+".json")).write_text(json.dumps(job))
                stage=work/ident/"stage";stage.mkdir(parents=True)
                (stage/"payload").write_bytes(b"data")
            (work/"installed.json").write_text(json.dumps({"digest":"0"*64,"version":"v0.1.0-fleet-beta.3"}))
            cfg={"role":"agent","jobDir":jobs,"workDir":work}
            with patch.object(runner,"read_json",side_effect=lambda p:json.loads(p.read_text())),patch.object(runner,"secure",side_effect=lambda p,**kw:p):
                preview=runner.prune_history(cfg,30,3,False,MagicMock())
                self.assertEqual([r["id"] for r in preview["candidates"]],[ids[2]])
                self.assertTrue((work/ids[2]).exists())
                result=runner.prune_history(cfg,30,3,True,MagicMock())
                self.assertEqual(result["removed"],[ids[2]])
                self.assertTrue((jobs/(ids[2]+".json")).exists())
                self.assertTrue((work/ids[0]).exists())
                self.assertTrue((work/ids[1]).exists())
                self.assertTrue((work/ids[5]).exists())
                self.assertEqual(runner.prune_history(cfg,30,3,False,MagicMock())["candidates"],[])
                unknown=jobs/(ids[5]+".json")
                j=json.loads(unknown.read_text());j["state"]="unknown";unknown.write_text(json.dumps(j))
                with self.assertRaises(ValueError): runner.prune_history(cfg,30,3,True,MagicMock())


class DatabaseCompatibilityTest(unittest.TestCase):
    def test_real_sqlite_catalog_and_table_loss(self):
        import sqlite3
        with tempfile.TemporaryDirectory() as folder:
            root=Path(folder).resolve()
            dbdir=root/"1panel"/"db";dbdir.mkdir(parents=True)
            db=dbdir/"core.db"
            with sqlite3.connect(db) as conn:
                conn.execute("CREATE TABLE fleet_nodes(id TEXT PRIMARY KEY)")
                conn.execute("INSERT INTO fleet_nodes VALUES ('existing')")
            with patch.object(runner,"secure",side_effect=lambda p,**kw:p):
                baseline={"core.db":runner.sqlite_catalog(db)}
                with sqlite3.connect(db) as conn:
                    conn.execute("CREATE TABLE fleet_new(id TEXT)")
                cfg={"baseDir":root}
                self.assertIn("fleet_new",runner.verify_live_catalog(cfg,baseline)["core.db"]["tables"])
                with self.assertRaises(ValueError): runner.verify_live_catalog(cfg,baseline,exact=True)
                with sqlite3.connect(db) as conn:
                    conn.execute("DROP TABLE fleet_nodes")
                with self.assertRaises(ValueError): runner.verify_live_catalog(cfg,baseline)
    def test_local_timeline_persists_phase_history(self):
        with tempfile.TemporaryDirectory() as folder:
            path=Path(folder)/"job.json"
            job={}
            with patch.object(runner,"read_json",side_effect=lambda p:json.loads(p.read_text())):
                runner.record(path,job,"preparing")
                runner.record(path,job,"applying")
                runner.record(path,job,"applying")
                runner.record(path,job,"confirmed","OK")
            self.assertEqual([e["state"] for e in json.loads(path.with_suffix(".events").read_text())],["preparing","applying","confirmed"])
            self.assertEqual(json.loads(path.read_text())["state"],"confirmed")
