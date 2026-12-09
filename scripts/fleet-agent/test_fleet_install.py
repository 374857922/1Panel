import argparse
import contextlib
import hashlib
import importlib
import io
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import Mock, patch
import zipfile

installer = importlib.import_module("fleet-install")


class FleetInstallTest(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.root = Path(scratch.name)
        self.stage = self.root / "stage"
        self.stage.mkdir()
        (self.stage / "fleet-install.py").touch()
        self.key = self.root / "key"
        self.key.write_bytes(bytes(32))
        self.release = {"version": "v0.1.4-fleet-beta.4", "revision": "a" * 40, "sha256": "b" * 64}
        self.args = argparse.Namespace(base_dir=self.root, port=18080, host="10.0.0.5", plan=False,
                                       yes=True, manifest=self.root / "manifest", bundle=self.root / "bundle")
        patcher = patch.object(installer, "protected_dir")
        patcher.start()
        self.addCleanup(patcher.stop)

    def test_existing_host_never_enters_fresh_install(self):
        with patch.object(installer, "assert_empty_host", return_value=False), patch.object(installer, "run") as run:
            with self.assertRaisesRegex(ValueError, "已有 1Panel"):
                installer.install(self.args, self.release, self.key, self.stage, "amd64", None)
            run.assert_not_called()

    def test_plan_on_empty_host_emits_identity_without_install(self):
        self.args.plan = True
        with patch.object(installer, "assert_empty_host", return_value=True), patch.object(installer, "run") as run, \
                patch.object(installer, "choose_port", return_value=18080), contextlib.redirect_stdout(io.StringIO()) as output:
            installer.install(self.args, self.release, self.key, self.stage, "arm64", None)
        self.assertIn('"arch": "arm64"', output.getvalue())
        self.assertIn('"port": 18080', output.getvalue())
        run.assert_not_called()

    def test_resume_refuses_different_signed_image_or_key(self):
        intent = {**self.release, "phase": "updater", "baseDir": str(self.root), "port": 18080,
                  "host": "10.0.0.5", "keySHA256": hashlib.sha256(self.key.read_bytes()).hexdigest()}
        with patch.object(installer, "run") as run:
            with self.assertRaisesRegex(ValueError, "同一发行包"):
                installer.install(self.args, {**self.release, "sha256": "c" * 64}, self.key, self.stage, "arm64", intent)
            self.key.write_bytes(b"a" * 32)
            with self.assertRaisesRegex(ValueError, "同一发行包"):
                installer.install(self.args, self.release, self.key, self.stage, "arm64", intent)
        run.assert_not_called()

    def test_resume_refuses_offline_mode_change(self):
        self.args.offline = True
        intent = {**self.release, "phase": "native", "offline": False, "baseDir": str(self.root),
                  "port": 18080, "host": "10.0.0.5", "keySHA256": hashlib.sha256(self.key.read_bytes()).hexdigest()}
        with patch.object(installer, "run") as run:
            with self.assertRaisesRegex(ValueError, "离线模式"):
                installer.install(self.args, self.release, self.key, self.stage, "amd64", intent)
            run.assert_not_called()

    def test_resume_at_updater_does_not_rewrite_native_installation(self):
        intent = {**self.release, "phase": "updater", "baseDir": str(self.root), "port": 18080,
                  "host": "10.0.0.5", "keySHA256": hashlib.sha256(self.key.read_bytes()).hexdigest()}
        commands = []

        def run(*argv, **kwargs):
            commands.append(argv)
            if argv[1] == "version":
                return '{"version":"v0.1.4-fleet-beta.4","revision":"' + "a" * 40 + '","arch":"amd64"}'
            if argv[:2] == ("systemctl", "restart"):
                raise subprocess.CalledProcessError(1, argv)

        with patch.object(installer, "run", side_effect=run), patch.object(installer, "ready"), \
                patch.object(installer, "cached_import"), patch.object(installer, "write_state") as write_state, \
                contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaises(subprocess.CalledProcessError):
                installer.install(self.args, self.release, self.key, self.stage, "amd64", intent)
        self.assertFalse(any(command[0] == "sh" for command in commands))
        self.assertTrue(any(len(command) > 1 and command[1] == self.stage / "install-updater.py" for command in commands))
        write_state.assert_not_called()

    def test_interrupted_bridge_does_not_reenable_timer_or_queue_install(self):
        cache, work, jobs = (self.root / name for name in ("cache", "work", "jobs"))
        for directory in (cache, work, jobs):
            directory.mkdir()
        verifier = self.stage / "fleet-updater-linux-amd64"
        runner = Mock(UPDATER="/usr/local/sbin/fleet-updater")
        runner.settings.return_value = {"role": "agent", "initialVersion": installer.BRIDGE_SOURCE,
                                        "workDir": work, "jobDir": jobs, "cacheDir": cache, "publicKeyFile": self.key}
        runner.secure.side_effect = lambda path, **kwargs: path
        runner.service_state.return_value = {"ActiveState": "inactive"}
        runner.read_json.return_value = {"state": "unknown", "target": installer.BRIDGE_TARGET,
                                         "digest": self.release["sha256"]}
        commands = []

        def run(*argv, **kwargs):
            commands.append(argv)
            if argv == (verifier, "version"):
                return json.dumps({**self.release, "arch": "amd64"})
            if argv[-1] == "verify-manifest":
                return json.dumps(self.release)
            if argv[-1] == "list":
                return json.dumps([{"version": installer.BRIDGE_SOURCE, "sha256": "c" * 64}])

        with patch.object(installer.importlib.util, "spec_from_file_location", return_value=Mock()), \
                patch.object(installer.importlib.util, "module_from_spec", return_value=runner), \
                patch.object(installer.verify, "file_hash", return_value="same"), \
                patch.object(installer, "cached_import"), patch.object(installer, "run", side_effect=run), \
                patch("builtins.input", return_value="UPGRADE"), contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaisesRegex(ValueError, "过渡未确认"):
                installer.bridge_upgrade(self.args, self.release, self.stage, "amd64")

        self.assertIn(("systemctl", "disable", "--now", "fleet-updater.timer"), commands)
        self.assertFalse(any(argv[:2] == ("systemctl", "enable") or "--submit" in argv for argv in commands))

    def test_single_file_installer_refuses_embedded_archive_size_mismatch(self):
        bootstrap = self.root / "fleet-install.pyz"
        archive = "1panel-fleet-linux-all-" + "a" * 40 + ".tar.gz"
        with zipfile.ZipFile(bootstrap, "w") as bundle:
            bundle.writestr("release/fleet-release.json", b"signed manifest")
            bundle.writestr("release/fleet-release.pub", bytes(32))
            bundle.writestr("release/" + archive, b"archive")
        args = argparse.Namespace(manifest=None, public_key=None)
        with patch.object(installer.sys, "argv", [str(bootstrap)]):
            key = installer.read_embedded_release(self.stage, args)
            self.assertEqual(key.read_bytes(), bytes(32))
            self.assertEqual(args.manifest.read_bytes(), b"signed manifest")
            with self.assertRaisesRegex(ValueError, "大小"):
                installer.unpack_embedded_archive(self.stage, {"archive": archive, "size": 6})
            result = installer.unpack_embedded_archive(self.stage, {"archive": archive, "size": 7})
        self.assertEqual(result.read_bytes(), b"archive")
