import importlib.util
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

spec=importlib.util.spec_from_file_location("self_update",Path(__file__).with_name("upgrade-updater.py"))
mod=importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

class SelfUpdateTest(unittest.TestCase):
    def test_restore_and_drift(self):
        with tempfile.TemporaryDirectory() as folder:
            work=Path(folder)
            ident="01234567-89ab-4def-8123-456789abcdef"
            backup=work/("self-update-"+ident);backup.mkdir()
            target=work/"fleet-updater";target.write_bytes(b"new")
            old=backup/"fleet-updater";old.write_bytes(b"old")
            j={"id":ident,"state":"applying","old":{"fleet-updater":{"sha256":mod.digest(old),"mode":0o755}},"new":{"fleet-updater":mod.digest(target)}}
            receipt=work/"receipt.json"
            with patch.object(mod,"FILES",{"fleet-updater":target}),patch.object(mod,"protected"):
                target.write_bytes(b"foreign")
                with self.assertRaises(ValueError): mod.restore(receipt,j,work)
                self.assertEqual(target.read_bytes(),b"foreign")
                target.write_bytes(b"new")
                mod.restore(receipt,j,work)
                self.assertEqual(target.read_bytes(),b"old")
                self.assertEqual(json.loads(receipt.read_text())["state"],"rolled_back")
