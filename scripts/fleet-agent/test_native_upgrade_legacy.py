import importlib.util
import unittest
import tempfile
import tarfile
import io
import hashlib
import os
from pathlib import Path
from unittest.mock import Mock, patch

spec = importlib.util.spec_from_file_location("bridge", Path(__file__).with_name("migrate-legacy.py"))
bridge = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bridge)

class LegacyBridgeTest(unittest.TestCase):
    def test_review_rejects_changed_binary_or_schema(self):
        original = {"binaries": {"agent": "old"}, "schemas": {"agent.db": {"tables": ["a"]}}}
        bridge.require_review(original, original.copy())
        for changed in ({"binaries": {"agent": "new"}, "schemas": original["schemas"]},
                        {"binaries": original["binaries"], "schemas": {}}):
            with self.assertRaisesRegex(ValueError, "fingerprint"):
                bridge.require_review(original, changed)

    def test_existing_updater_rejected(self):
        runner = Mock()
        runner.CONFIG = Path("/etc/1panel/fleet-updater.json")
        runner.UPDATER = "/usr/local/sbin/fleet-updater"
        with patch.object(bridge.os.path, "lexists", return_value=True):
            with self.assertRaisesRegex(ValueError, "existing updater"):
                bridge.absent_updater(runner)

    def test_host_reservation_refuses_second_workspace(self):
        with tempfile.TemporaryDirectory() as temp:
            marker = Path(temp) / "marker"
            write = Mock()
            with patch.object(bridge, "protected"):
                bridge.reserve_host(marker, Path("/root/first"), write)
                with self.assertRaisesRegex(ValueError, "already reserved"):
                    bridge.reserve_host(marker, Path("/root/second"), write)
            write.assert_called_once_with(marker / "work.json", {"work": "/root/first"})

    def test_literal_control_never_evaluates_shell(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "1pctl"
            with patch.object(bridge, "protected", return_value=path):
                path.write_text("BASE_DIR='/opt'\nORIGINAL_PORT=18080\nORIGINAL_PASSWORD=secret\n")
                self.assertEqual(bridge.literal_control(path), {"BASE_DIR": "/opt", "ORIGINAL_PORT": "18080"})
                path.write_text("BASE_DIR=$(touch /tmp/bad)\n")
                with self.assertRaisesRegex(ValueError, "nonliteral"):
                    bridge.literal_control(path)
                path.write_text("BASE_DIR=/opt\nBASE_DIR=/other\n")
                with self.assertRaisesRegex(ValueError, "duplicate"):
                    bridge.literal_control(path)

    def test_discovery_rejects_stale_base_and_port(self):
        runner = Mock()
        runner.service_state.return_value = {"LoadState": "loaded"}
        with patch.object(bridge, "live_database", side_effect=[Path("/srv/1panel/db/agent.db"), Path("/srv/1panel/db/core.db")]), patch.object(bridge, "literal_control", return_value={"BASE_DIR": "/opt"}):
            with self.assertRaisesRegex(ValueError, "BASE_DIR differs"):
                bridge.discover(runner, None, None)
        with patch.object(bridge, "live_database", side_effect=[Path("/srv/1panel/db/agent.db"), Path("/srv/1panel/db/core.db")]), patch.object(bridge, "literal_control", return_value={"BASE_DIR": "/srv", "ORIGINAL_PORT": "18080"}), patch.object(bridge, "read_settings", return_value={"ServerPort": "18081"}):
            with self.assertRaisesRegex(ValueError, "port differs"):
                bridge.discover(runner, None, None)

    def test_recovery_phase_fences(self):
        bridge.recovery_state("applying", "rollback")
        bridge.recovery_state("provisioning", "provision")
        for phase, mode in (("provisioning", "rollback"), ("local_verified", "rollback"), ("applying", "provision")):
            with self.assertRaisesRegex(ValueError, "not permitted"):
                bridge.recovery_state(phase, mode)

    def test_configuration_archive_rejects_traversal_and_outside_root(self):
        for name in ("etc/1panel/../../root/bad", "/etc/1panel/key", "root/key"):
            with self.assertRaisesRegex(ValueError, "unsafe configuration"):
                bridge.configuration_members([tarfile.TarInfo(name)], [Path("/etc/1panel")])

    def test_configuration_archive_rejects_duplicates(self):
        item = tarfile.TarInfo("etc/1panel/key")
        with self.assertRaisesRegex(ValueError, "unsafe configuration"):
            bridge.configuration_members([item, item], [Path("/etc/1panel")])
        self.assertEqual(len(bridge.configuration_members([item], [Path("/etc/1panel")])), 1)

    def test_preapply_restart_only_before_replacement(self):
        for phase in ("stopping", "snapshotting", "backing_up_configuration", "pre_apply_restart_required"):
            bridge.recovery_state(phase, "restart")
        for phase in ("applying", "provisioning", "local_verified"):
            with self.assertRaisesRegex(ValueError, "not permitted"):
                bridge.recovery_state(phase, "restart")

    def test_compensation_only_removes_unchanged_created_file(self):
        installer = bridge.load(Path(__file__).parent, "install-updater")
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "new.conf"
            path.write_bytes(b"original")
            path.chmod(0o600)
            digest = hashlib.sha256(b"original").hexdigest()
            with patch.object(installer, "checked", side_effect=lambda p: p.stat()):
                path.write_bytes(b"changed")
                with self.assertRaisesRegex(ValueError, "operator review"):
                    installer.compensate_created([(path, digest, 0o600)])
                self.assertEqual(path.read_bytes(), b"changed")
                path.write_bytes(b"original")
                installer.compensate_created([(path, digest, 0o600)])
                self.assertFalse(path.exists())

    def test_configuration_restore_real_file_and_digest_failure(self):
        tx = bridge.load(Path(__file__).parent, "native-upgrade-transaction")
        runner = Mock()
        check = Mock()
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            work = root / "work"
            work.mkdir()
            cfg = root / "config"
            cfg.mkdir()
            key = cfg / "key"
            key.write_bytes(b"old-private-key")
            key.chmod(0o600)
            archive = work / "configuration.tar"
            with tarfile.open(archive, "w") as tar:
                tar.add(cfg, arcname=str(cfg).lstrip("/"))
            runner.read_json.return_value = {"sha256": tx.file_hash(archive), "roots": [str(cfg)]}
            key.write_bytes(b"new-key")
            with patch.object(bridge, "protected", side_effect=lambda p, **kwargs: Path(p)):
                bridge.restore_configuration(work, runner, tx, check)
                self.assertEqual(key.read_bytes(), b"old-private-key")
                self.assertEqual(key.stat().st_mode & 0o777, 0o600)
                key.write_bytes(b"new-key")
                runner.read_json.return_value["sha256"] = "0" * 64
                with self.assertRaisesRegex(ValueError, "checksum"):
                    bridge.restore_configuration(work, runner, tx, check)
                self.assertEqual(key.read_bytes(), b"new-key")

    def test_trusted_base_owner_propagated_only_when_explicit(self):
        cfg = {"role": "core", "baseDir": Path("/mydata"), "corePort": 18080, "trustedBaseOwner": 1000}
        args = bridge.provision_args(Path("/root/stage"), cfg, Path("/root/key"))
        self.assertEqual(args[args.index("--trusted-base-owner")+1], "1000")

    def test_role_specific_provisioning(self):
        for role, port in (("core", 18080), ("agent", 0)):
            args = bridge.provision_args(Path("/root/stage"), {"role": role, "baseDir": Path("/opt"), "corePort": port}, Path("/root/key"))
            self.assertEqual("--core-port" in args, role == "core")
            self.assertEqual("--offline" in args, role == "core")
            self.assertNotIn("--apply", args)
            self.assertIn("--defer-timer", args)
            self.assertEqual(args[1], bridge.HERE / "install-updater.py")
            self.assertIn(bridge.TARGET, args)

    def test_incorrect_core_port_refused_before_touching_services(self):
        runner = Mock()
        runner.service_state.return_value = {"LoadState": "loaded"}
        with self.assertRaisesRegex(ValueError, "loopback port"):
            bridge.layout(runner, Path("/opt"), 0)

if __name__ == "__main__":
    unittest.main()
