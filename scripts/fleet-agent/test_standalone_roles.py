"""Run the real standalone shell control flow in an isolated fake host.

Filesystem destinations are relocated to a temporary directory; systemctl,
binary/host checks and enrollment are doubles. No actual services are touched.
"""
import os
import socket
import subprocess
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent

class StandaloneRoles(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.pkg = self.root / "pkg"
        self.pkg.mkdir()
        self.bin = self.root / "usr/local/bin"
        self.sbin = self.root / "usr/local/sbin"
        self.units = self.root / "etc/systemd/system"
        self.config = self.root / "etc/1panel"
        self.base = self.root / "data"
        self.mocks = self.root / "mock"
        for p in (self.bin, self.sbin, self.units, self.config, self.mocks):
            p.mkdir(parents=True)
        script = (HERE/"install-standalone.sh").read_text()
        # Relocate every host write, including generated 1pctl commands.
        for path in ("/usr/local/bin", "/usr/local/sbin", "/etc/systemd/system", "/etc/1panel"):
            script = script.replace(path, str(self.root)+path)
        self.script = self.pkg/"install-standalone.sh"
        self.script.write_text(script)
        (self.pkg/"platform.sh").write_text("fleet_require_systemd(){ :; }\nfleet_require_tools(){ :; }\nfleet_check_binary(){ test -x \"$1\"; }\nfleet_same_binary(){ cmp -s \"$1\" \"$2\"; }\n")
        for name in ("1panel-agent.service", "1panel-core.service"):
            (self.pkg/name).write_text("[Service]\n")
        for name in ("preflight.sh", "bootstrap.sh"):
            (self.pkg/name).write_text("exit 0\n")
        for name in ("1panel-agent", "fleet-agent", "1panel-core", "fleet-ca"):
            p=self.pkg/name
            p.write_text("#!/bin/sh\nexit 0\n")
            p.chmod(0o755)
        self.mock("id", "echo 0")
        # The real installer specifies root ownership; the mock drops these
        # flags so the regression also runs without root on Actions.
        self.mock("install", 'if [ "$1" = -o ] && [ "$3" = -g ]; then shift 4; fi\nexec /usr/bin/install "$@"')
        self.mock("systemctl", 'printf "%s\\n" "$*" >> "$MOCK_LOG"\nif [ "$1" = show ]; then\n  if [ -f "$MOCK_CORE_UNIT" ]; then echo loaded; else echo not-found; exit 1; fi\nfi\nexit 0')
        self.log=self.root/"systemctl.log"
        self.env={**os.environ,"PATH":str(self.mocks)+":"+os.environ["PATH"],"MOCK_LOG":str(self.log),"MOCK_CORE_UNIT":str(self.units/"1panel-core.service")}
        self.sock=socket.socket(socket.AF_UNIX)
        self.addCleanup(self.sock.close)
        self.sock.bind(str(self.config/"agent.sock"))

    def mock(self,name,body):
        path=self.mocks/name
        path.write_text("#!/bin/sh\n"+body+"\n")
        path.chmod(0o755)

    def run_install(self,role,*options):
        return subprocess.run(["sh",str(self.script),"--role",role,"--base-dir",str(self.base),"--port","18080","--password","test-only","--entrance","test-entry",*options],env=self.env,capture_output=True,text=True,timeout=15)

    def test_fresh_agent_has_no_core(self):
        (self.pkg/"1panel-core").unlink()
        (self.pkg/"fleet-ca").unlink()
        result=self.run_install("agent")
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertTrue((self.units/"1panel-agent.service").is_file())
        self.assertTrue((self.bin/"1panel-agent").is_file())
        self.assertTrue((self.sbin/"fleet-agent").is_file())
        self.assertFalse((self.units/"1panel-core.service").exists())
        self.assertFalse((self.bin/"1panel-core").exists())
        self.assertFalse((self.sbin/"fleet-ca").exists())
        self.assertFalse((self.config/"fleet-ca").exists())
        ctl=self.bin/"1pctl"
        self.assertEqual(ctl.stat().st_mode & 0o777,0o700)
        self.assertNotIn("1panel-core.service",ctl.read_text())
        self.assertEqual(subprocess.run([str(ctl),"restart"],env=self.env).returncode,0)
        self.assertIn("restart 1panel-agent.service",self.log.read_text())
        self.assertNotIn("stop 1panel-core.service",self.log.read_text())

    def test_core_installs_both_services(self):
        result=self.run_install("core")
        self.assertEqual(result.returncode,0,result.stderr)
        for name in ("1panel-agent","1panel-core"):
            self.assertTrue((self.units/(name+".service")).is_file())
            self.assertTrue((self.bin/name).is_file())
            self.assertIn("enable --now "+name+".service",self.log.read_text())
        self.assertTrue((self.sbin/"fleet-ca").is_file())
        self.assertIn("1panel-core.service",(self.bin/"1pctl").read_text())

    def test_agent_refuses_existing_core_before_mutation(self):
        core=self.units/"1panel-core.service"
        core.write_text("existing core")
        result=self.run_install("agent")
        self.assertNotEqual(result.returncode,0)
        self.assertEqual(core.read_text(),"existing core")
        self.assertFalse((self.bin/"1pctl").exists())
        self.assertFalse((self.bin/"1panel-agent").exists())
        self.assertNotIn("stop ",self.log.read_text())

    def test_agent_refuses_orphan_core_database(self):
        db=self.base/"1panel/db/core.db"
        db.parent.mkdir(parents=True)
        db.write_bytes(b"existing data")
        result=self.run_install("agent")
        self.assertNotEqual(result.returncode,0)
        self.assertEqual(db.read_bytes(),b"existing data")
        self.assertFalse((self.bin/"1pctl").exists())

    def test_agent_refuses_unknown_systemctl_state(self):
        self.mock("systemctl","exit 1")
        result=self.run_install("agent")
        self.assertNotEqual(result.returncode,0)
        self.assertFalse((self.bin/"1pctl").exists())

    @unittest.skipUnless(getattr(os, "geteuid", lambda: -1)() == 0, "requires root ownership checks")
    def test_managed_offline_dropins_and_retry(self):
        for _ in range(2):
            result = self.run_install("core", "--fresh-managed", "--offline")
            self.assertEqual(result.returncode, 0, result.stderr)
            for name in ("1panel-core", "1panel-agent"):
                config = self.units / (name + ".service.d") / "10-offline.conf"
                self.assertIn("Environment=PANEL_OFFLINE=true", config.read_text())
                self.assertIn("Environment=PANEL_FLEET_RELEASE_OFFLINE=true", config.read_text())

    @unittest.skipUnless(getattr(os, "geteuid", lambda: -1)() == 0, "requires root ownership checks")
    def test_managed_reuses_control_plane_and_refuses_binary_drift(self):
        first = self.run_install("core", "--fresh-managed")
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertNotIn("test-only", first.stdout)
        control = self.bin / "1pctl"
        original = control.read_bytes()
        identity = self.config / "fleet-ca/control-plane-id"
        initial_id = identity.read_bytes()
        second = self.run_install("core", "--fresh-managed")
        self.assertEqual(second.returncode, 0, second.stderr)
        self.assertEqual(control.read_bytes(), original)
        self.assertEqual(identity.read_bytes(), initial_id)
        binary = self.bin / "1panel-core"
        binary.write_bytes(b"changed by the operator")
        rejected = self.run_install("core", "--fresh-managed")
        self.assertNotEqual(rejected.returncode, 0)
        self.assertEqual(binary.read_bytes(), b"changed by the operator")

if __name__ == "__main__":
    unittest.main()
