import importlib.util
from pathlib import Path
import sqlite3
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("snapshot", Path(__file__).with_name("native-upgrade-snapshot.py"))
snap = importlib.util.module_from_spec(spec)
spec.loader.exec_module(snap)


class ColdSnapshotTest(unittest.TestCase):
    def test_committed_wal_is_included(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            source, target = root / "wal.db", root / "snapshot.db"
            conn = sqlite3.connect(source)
            try:
                conn.execute("PRAGMA journal_mode=WAL")
                conn.execute("PRAGMA wal_autocheckpoint=0")
                conn.execute("CREATE TABLE example(value TEXT)")
                conn.execute("INSERT INTO example VALUES ('wal-only')")
                conn.commit()
                self.assertTrue(Path(str(source) + "-wal").exists())
                snap.sqlite_snapshot(source, target)
                with sqlite3.connect(target) as copied:
                    self.assertEqual(copied.execute("SELECT value FROM example").fetchall(), [("wal-only",)])
            finally:
                conn.close()

    def test_snapshot_and_refusal(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            base = root / "base"
            dbdir = base / "1panel" / "db"
            dbdir.mkdir(parents=True)
            for name in snap.MANDATORY:
                with sqlite3.connect(dbdir / name) as conn:
                    conn.execute("CREATE TABLE example(value TEXT)")
                    conn.execute("INSERT INTO example VALUES ('committed')")
            bins = []
            for name in ("1panel-core", "1panel-agent", "fleet-agent"):
                p = root / name
                p.write_bytes(name.encode())
                p.chmod(0o700)
                bins.append(p)
            dest = root / "snapshot"
            result = snap.snapshot(base, dest, check=lambda: None, binaries=bins)
            self.assertEqual(result["state"], "cold_snapshot_verified")
            self.assertFalse(result["installed"])
            for name in snap.MANDATORY:
                with sqlite3.connect(dest / "db" / name) as conn:
                    self.assertEqual(conn.execute("SELECT value FROM example").fetchall(), [("committed",)])
            with self.assertRaises(ValueError):
                snap.snapshot(base, dest, check=lambda: None, binaries=bins)
            (dbdir / "unknown").write_text("unknown")
            with self.assertRaises(ValueError):
                snap.snapshot(base, root / "bad", check=lambda: None, binaries=bins)
            self.assertFalse((root / "bad").exists())

    def test_symlink_source_is_rejected(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            real = root / "real.db"
            with sqlite3.connect(real) as conn:
                conn.execute("CREATE TABLE example(value TEXT)")
            link = root / "link.db"
            link.symlink_to(real)
            with self.assertRaises(ValueError):
                snap.regular(link)


if __name__ == "__main__":
    unittest.main()
