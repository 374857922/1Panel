#!/usr/bin/env python3
"""Run on Python 3.7 and modern Python; no privileged production operations."""
import importlib.util
import pathlib
import unittest

ROOT = pathlib.Path(__file__).resolve().parent

def load(name):
    spec = importlib.util.spec_from_file_location(name.replace("-", "_"), str(ROOT / (name + ".py")))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module

class VendorPythonCompat(unittest.TestCase):
    def test_path_policy_matches_pathlib(self):
        for name in ("fleet-updater-runner", "native-upgrade-snapshot", "migrate-legacy"):
            fn = load(name).path_is_relative_to
            base = pathlib.Path("/opt/1panel")
            for path, expected in (
                ("/opt/1panel", True), ("/opt/1panel/db", True),
                ("/opt/1panel-other", False), ("/opt", False), ("/etc/1panel", False),
            ):
                with self.subTest(module=name, path=path):
                    self.assertEqual(fn(pathlib.Path(path), base), expected)

if __name__ == "__main__":
    unittest.main()
