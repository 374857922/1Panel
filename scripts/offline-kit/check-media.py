#!/usr/bin/env python3
"""Verify root-protected vendor media with Python 3.7+, no find/xargs."""
import hashlib
import os
import re
import stat
import sys
from pathlib import Path

ENTRY = re.compile(r"([0-9a-f]{64})  \./([A-Za-z0-9_.+:%~-]+(?:/[A-Za-z0-9_.+:%~-]+)*)")

def protected(path, directory):
    s = path.lstat()
    if s.st_uid != 0 or s.st_mode & 0o022:
        raise ValueError("Unprotected media path: " + str(path))
    if directory:
        if not stat.S_ISDIR(s.st_mode):
            raise ValueError("Not a directory: " + str(path))
    elif not stat.S_ISREG(s.st_mode) or s.st_nlink != 1:
        raise ValueError("Not a regular single-link file: " + str(path))

def root_dir(path):
    if not path.is_absolute() or path.resolve(strict=True) != path:
        raise ValueError("Noncanonical path: " + str(path))
    for parent in (path,) + tuple(path.parents):
        protected(parent, True)

def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1024*1024), b""):
            h.update(chunk)
    return h.hexdigest()

def verify(kit):
    root_dir(kit)
    actual = set()
    def fail(exc):
        raise exc
    for base, dirs, files in os.walk(str(kit), followlinks=False, onerror=fail):
        for name in dirs:
            protected(Path(base)/name, True)
        for name in files:
            path = Path(base)/name
            protected(path, False)
            actual.add(str(path.relative_to(kit)))
    expected = {}
    for line in (kit/"SHA256SUMS").read_text(encoding="ascii").splitlines():
        m = ENTRY.fullmatch(line)
        if not m:
            raise ValueError("Invalid manifest entry")
        sha, name = m.groups()
        if any(p in (".","..") for p in name.split("/")) or name in expected or name == "SHA256SUMS":
            raise ValueError("Unsafe/duplicate manifest path: "+name)
        expected[name] = sha
    if actual != set(expected) | {"SHA256SUMS"}:
        raise ValueError("Manifest file coverage mismatch")
    for name, sha in expected.items():
        if digest(kit/name) != sha:
            raise ValueError("Media digest mismatch: "+name)
    print("Media integrity OK")

if __name__ == "__main__":
    try:
        if len(sys.argv) != 2:
            raise ValueError("usage: check-media.py DIRECTORY")
        verify(Path(sys.argv[1]))
    except (OSError, ValueError) as exc:
        raise SystemExit("ERROR: " + str(exc))
