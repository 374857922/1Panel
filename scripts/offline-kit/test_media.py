#!/usr/bin/env python3
"""Media integrity regressions, no production files touched; root CI only."""
import hashlib
import importlib.util
import os
from pathlib import Path
import tempfile
import unittest

spec=importlib.util.spec_from_file_location("media", str(Path(__file__).with_name("check-media.py")))
media=importlib.util.module_from_spec(spec)
spec.loader.exec_module(media)

@unittest.skipUnless(os.geteuid()==0,"requires root-controlled fixture")
class TestMedia(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory(dir="/root")
        self.kit=Path(self.tmp.name)
        self.payload=self.kit/"payload"
        self.payload.write_bytes(b"valid")
        self.manifest=self.kit/"SHA256SUMS"
        self.manifest.write_text(hashlib.sha256(b"valid").hexdigest()+"  ./payload\n")
    def tearDown(self):
        self.tmp.cleanup()
    def reject(self):
        with self.assertRaises((OSError,ValueError)):
            media.verify(self.kit)
    def test_valid(self):
        media.verify(self.kit)
    def test_tamper(self):
        self.payload.write_bytes(b"changed")
        self.reject()
    def test_extra(self):
        (self.kit/"extra").touch()
        self.reject()
    def test_symlink(self):
        (self.kit/"link").symlink_to(self.payload)
        self.reject()
    def test_hardlink(self):
        os.link(str(self.payload),str(self.kit/"link"))
        self.reject()
    def test_writable(self):
        self.payload.chmod(0o666)
        self.reject()
    def test_traversal(self):
        self.manifest.write_text("0"*64+"  ./../payload\n")
        self.reject()
    def test_duplicate(self):
        text=self.manifest.read_text()
        self.manifest.write_text(text+text)
        self.reject()
    def test_missing(self):
        self.payload.unlink()
        self.reject()
    def test_parent(self):
        self.kit.chmod(0o777)
        self.reject()
if __name__=="__main__":
    unittest.main()
