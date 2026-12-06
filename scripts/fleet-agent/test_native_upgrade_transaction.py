import hashlib
import importlib.util
import sqlite3
import struct
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

def load_module(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod

snap = load_module("snapshot", "native-upgrade-snapshot.py")
tx = load_module("transaction", "native-upgrade-transaction.py")


def fake_elf(arch, tag):
    header = bytearray(64)
    header[:6] = b"\x7fELF\x02\x01"
    struct.pack_into("<H", header, 18, {"amd64": 62, "arm64": 183}[arch])
    return bytes(header) + tag.encode("ascii")


def make_env(root, arch="amd64"):
    base = root / "base"
    dbdir = base / "1panel" / "db"
    dbdir.mkdir(parents=True)
    for name in snap.MANDATORY:
        with sqlite3.connect(dbdir / name) as conn:
            conn.execute("CREATE TABLE example(value TEXT)")
            conn.execute("INSERT INTO example VALUES ('before-upgrade')")
    bindir = root / "live-bin"
    bindir.mkdir()
    bins = []
    for name in ("1panel-core", "1panel-agent", "fleet-agent"):
        p = bindir / name
        p.write_bytes(fake_elf(arch, "old-" + name))
        p.chmod(0o755)
        bins.append(p)
    snapshot_dir = root / "cold-snapshot"
    snap.snapshot(base, snapshot_dir, check=lambda: None, binaries=bins)

    stage = root / "stage"
    stage.mkdir()
    sums = []
    for name in ("1panel-core", "1panel-agent", "fleet-agent"):
        data = fake_elf(arch, "new-" + name)
        (stage / name).write_bytes(data)
        sums.append(f"{hashlib.sha256(data).hexdigest()}  {name}")
    (stage / "SHA256SUMS").write_text("\n".join(sums) + "\n", encoding="ascii")
    (stage / "BUILD-INFO").write_text(
        f"revision={'a' * 40}\nplatform=linux/{arch}\nkvm_sha256={'b' * 64}\n",
        encoding="ascii",
    )
    return base, dbdir, bins, snapshot_dir, stage


class NativeUpgradeTransactionTest(unittest.TestCase):
    def test_apply_and_rollback_end_to_end(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            base, dbdir, bins, snapshot_dir, stage = make_env(root, "amd64")

            applied = tx.apply_upgrade(stage, snapshot_dir, "amd64", check=lambda: None, binaries=bins)
            self.assertEqual(applied["state"], "upgrade_applied")
            self.assertFalse(applied["automaticStart"])
            for live in bins:
                self.assertIn(b"new-" + live.name.encode(), live.read_bytes())

            # Simulate post-upgrade DB migration in WAL mode with uncommitted/new rows.
            core_db = dbdir / "core.db"
            # Last normal close checkpoints/removes WAL. Simulate a process
            # exit without SQLite cleanup, leaving committed WAL sidecars.
            subprocess.run([sys.executable, "-c", """
import os, sqlite3, sys
conn=sqlite3.connect(sys.argv[1])
conn.execute("PRAGMA journal_mode=WAL")
conn.execute("PRAGMA wal_autocheckpoint=0")
conn.execute("INSERT INTO example VALUES ('after-upgrade-bad')")
conn.commit()
os._exit(0)
""", str(core_db)], check=True)
            self.assertTrue((dbdir / "core.db-wal").exists())

            restored = tx.rollback_upgrade(snapshot_dir, base, check=lambda: None, binaries=bins)
            self.assertEqual(restored["state"], "cold_snapshot_restored")
            self.assertFalse(restored["automaticStart"])
            self.assertFalse((dbdir / "core.db-wal").exists())
            for name in snap.MANDATORY:
                with sqlite3.connect(dbdir / name) as conn:
                    self.assertEqual(conn.execute("SELECT value FROM example").fetchall(), [("before-upgrade",)])
            for live in bins:
                self.assertIn(b"old-" + live.name.encode(), live.read_bytes())

    def test_apply_refuses_stale_snapshot_drift(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            _, _, bins, snapshot_dir, stage = make_env(root, "amd64")
            bins[0].write_bytes(fake_elf("amd64", "drifted"))
            with self.assertRaises(ValueError):
                tx.apply_upgrade(stage, snapshot_dir, "amd64", check=lambda: None, binaries=bins)

    def test_apply_auto_compensates_on_partial_failure(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            _, _, bins, snapshot_dir, stage = make_env(root, "amd64")
            calls = {"n": 0}

            def flaky_install(src, dst, mode, uid=None, gid=None):
                calls["n"] += 1
                if calls["n"] == 2:
                    raise OSError("simulated disk full")
                tx.atomic_replace_file(src, dst, mode, uid, gid)

            with self.assertRaises(OSError):
                tx.apply_upgrade(stage, snapshot_dir, "amd64", check=lambda: None, binaries=bins, installer=flaky_install)
            # Binary 0 must be automatically restored back to old snapshot bytes.
            for live in bins:
                self.assertIn(b"old-" + live.name.encode(), live.read_bytes())

    def test_rollback_refuses_corrupted_snapshot(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            base, dbdir, bins, snapshot_dir, _ = make_env(root, "amd64")
            with sqlite3.connect(dbdir / "core.db") as conn:
                conn.execute("INSERT INTO example VALUES ('live-state')")
            # Corrupt snapshot DB copy.
            (snapshot_dir / "db" / "core.db").write_bytes(b"corrupted")
            with self.assertRaises(ValueError):
                tx.rollback_upgrade(snapshot_dir, base, check=lambda: None, binaries=bins)
            # Live DB must remain untouched.
            with sqlite3.connect(dbdir / "core.db") as conn:
                rows = conn.execute("SELECT value FROM example").fetchall()
                self.assertEqual(rows, [("before-upgrade",), ("live-state",)])

    def test_apply_refuses_wrong_elf_arch(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            _, _, bins, snapshot_dir, stage = make_env(root, "amd64")
            wrong = fake_elf("arm64", "new-fleet-agent")
            (stage / "fleet-agent").write_bytes(wrong)
            sums = []
            for name in ("1panel-core", "1panel-agent", "fleet-agent"):
                sums.append(f"{hashlib.sha256((stage / name).read_bytes()).hexdigest()}  {name}")
            (stage / "SHA256SUMS").write_text("\n".join(sums) + "\n", encoding="ascii")
            with self.assertRaises(ValueError):
                tx.apply_upgrade(stage, snapshot_dir, "amd64", check=lambda: None, binaries=bins)


if __name__ == "__main__":
    unittest.main()
