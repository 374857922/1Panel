import hashlib
import importlib.util
import io
from pathlib import Path
import struct
import tarfile
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("verify_offline", Path(__file__).with_name("verify-offline.py"))
verify = importlib.util.module_from_spec(spec)
spec.loader.exec_module(verify)


class OfflineVerifierTest(unittest.TestCase):
    def bundle(self, path, mode):
        data = {name: b"test\n" for name in verify.REQUIRED - {"SHA256SUMS"}}
        header = bytearray(20)
        header[:6] = b"\x7fELF\x02\x01"
        struct.pack_into("<H", header, 18, 62 if mode == "wrong-elf" else 183)
        for name in verify.BINARIES:
            data[name] = bytes(header)
        data["BUILD-INFO"] = ("revision=" + "a"*40 + "\nplatform=linux/arm64\nkvm_sha256=" + "b"*64 + "\n").encode()
        data["SHA256SUMS"] = "".join(hashlib.sha256(raw).hexdigest()+"  "+name+"\n" for name, raw in data.items()).encode()
        if mode == "tampered":
            data["README.md"] = b"tampered"
        if mode == "extra":
            data["extra.sh"] = b"not in manifest"
        with tarfile.open(path, "w:gz") as tar:
            for name, raw in data.items():
                entry = tarfile.TarInfo("./"+name)
                entry.size = len(raw)
                tar.addfile(entry, io.BytesIO(raw))
            if mode == "traversal":
                entry = tarfile.TarInfo("../escape")
                tar.addfile(entry, io.BytesIO(b""))
            if mode == "link":
                entry = tarfile.TarInfo("evil.sh")
                entry.type = tarfile.SYMTYPE
                entry.linkname = "/etc/passwd"
                tar.addfile(entry)
            if mode == "duplicate":
                entry = tarfile.TarInfo("README.md")
                tar.addfile(entry, io.BytesIO(b""))
        return verify.file_hash(path)

    def test_verified_stage_and_bad_archives(self):
        for mode in ("valid", "tampered", "extra", "wrong-elf", "traversal", "link", "duplicate", "wrong-hash"):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as folder:
                root = Path(folder)
                archive = root / "bundle.tar.gz"
                digest = self.bundle(archive, mode)
                if mode == "wrong-hash":
                    digest = "0" * 64
                stage = root / "stage"
                if mode == "valid":
                    result = verify.verify_and_stage(archive, digest, stage, "arm64")
                    self.assertFalse(result["installed"])
                    self.assertTrue((stage / "1panel-core").exists())
                    with self.assertRaises(ValueError):
                        verify.verify_and_stage(archive, digest, stage, "arm64")
                else:
                    with self.assertRaises(ValueError):
                        verify.verify_and_stage(archive, digest, stage, "arm64")
                    self.assertFalse(stage.exists())
                    self.assertFalse((root / "escape").exists())


if __name__ == "__main__":
    unittest.main()
