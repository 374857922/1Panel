#!/usr/bin/env python3
"""Prepare a local, cold rollback snapshot for an existing 1Panel installation.

Does not stop/start services, install binaries, restore databases, or change
configuration. Run only during an administrator-controlled maintenance window
after stopping all writers. Snapshot contains sensitive database material.
"""
import argparse
import hashlib
import json
import os
import platform
import re
import shutil
import sqlite3
import stat
import subprocess
import tempfile
import time
from contextlib import closing
from pathlib import Path

SERVICES = ("fleet-agent.service", "1panel-core.service", "1panel-agent.service")
BINARIES = (Path("/usr/local/bin/1panel-core"), Path("/usr/local/bin/1panel-agent"),
            Path("/usr/local/sbin/fleet-agent"))
MANDATORY = {"core.db", "agent.db", "task.db", "alert.db"}


def path_is_relative_to(path, base):
    """Path.is_relative_to equivalent for vendor-maintained Python 3.7."""
    try:
        path.relative_to(base)
        return True
    except ValueError:
        return False


def regular(path):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or path.resolve(strict=True) != path:
        raise ValueError("unsafe snapshot source: " + str(path))
    return info


def quiescent(services=SERVICES):
    for unit in services:
        result = subprocess.run(["systemctl", "show", unit, "--no-pager",
                                 "--property=LoadState,ActiveState,MainPID"],
                                check=True, capture_output=True, text=True, timeout=15)
        fields = dict(line.split("=", 1) for line in result.stdout.splitlines() if "=" in line)
        if fields.get("LoadState") != "loaded" or fields.get("ActiveState") != "inactive" or fields.get("MainPID") != "0":
            raise ValueError("service is not loaded and inactive: " + unit)


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def sqlite_snapshot(source, target):
    regular(source)
    # SQLite backup API captures committed WAL content without copying
    # an inconsistent pair of database and WAL files.
    for suffix in ("-wal", "-shm", "-journal"):
        sidecar = Path(str(source) + suffix)
        if sidecar.exists() or sidecar.is_symlink():
            regular(sidecar)
    deadline = time.monotonic() + 300

    def progress(status, remaining, total):
        if time.monotonic() > deadline:
            raise TimeoutError("SQLite backup exceeded the allowed time")

    with closing(sqlite3.connect(source.as_uri() + "?mode=ro", uri=True, timeout=5)) as src:
        with closing(sqlite3.connect(target, timeout=5)) as dst:
            src.backup(dst, pages=128, progress=progress, sleep=0.1)
            dst.commit()
            # Store a standalone snapshot, not a WAL-mode database that may
            # create fresh sidecars when later opened for integrity checks.
            if dst.execute("PRAGMA journal_mode=DELETE").fetchone()[0] != "delete":
                raise ValueError("cannot normalize snapshot journal mode")
            result = dst.execute("PRAGMA quick_check").fetchall()
            if result != [("ok",)]:
                raise ValueError("SQLite snapshot integrity check failed")
    os.chmod(target, 0o600)


def snapshot(base, destination, check=quiescent, binaries=BINARIES, mandatory=MANDATORY):
    base = base.resolve(strict=True)
    dbdir = base / "1panel" / "db"
    if not dbdir.is_dir() or dbdir.resolve(strict=True) != dbdir:
        raise ValueError("invalid 1Panel database directory")
    # Destination must be outside live 1Panel data and not exist.
    parent = destination.parent.resolve(strict=True)
    final = parent / destination.name
    if final.exists() or final.is_symlink() or path_is_relative_to(final, base / "1panel"):
        raise ValueError("choose a new snapshot destination outside live 1Panel data")
    check()
    files = sorted(dbdir.iterdir())
    databases = [p for p in files if p.suffix == ".db"]
    if not mandatory <= {p.name for p in databases}:
        raise ValueError("missing required native databases")
    # Refuse unknown objects rather than silently omitting them.
    allowed = {p.name + suffix for p in databases for suffix in ("", "-wal", "-shm", "-journal")}
    if any(p.name not in allowed for p in files):
        raise ValueError("unrecognized file in native database directory")
    infos = {p: regular(p) for p in files}
    for p in binaries:
        infos[p] = regular(p)
        if not infos[p].st_mode & 0o111:
            raise ValueError("native component is not executable")
    if shutil.disk_usage(parent).free < sum(v.st_size for v in infos.values()) * 2 + (64 << 20):
        raise ValueError("insufficient snapshot disk space")
    with tempfile.TemporaryDirectory(prefix=".fleet-cold-snapshot-", dir=parent) as folder:
        stage = Path(folder)
        (stage / "db").mkdir(mode=0o700)
        (stage / "bin").mkdir(mode=0o700)
        manifest = []
        for src in databases:
            if not re.fullmatch(r"[A-Za-z0-9_.-]+\.db", src.name):
                raise ValueError("unsupported database name")
            dst = stage / "db" / src.name
            sqlite_snapshot(src, dst)
            manifest.append({"path": "db/" + src.name, "sha256": digest(dst),
                             "sourceMode": stat.S_IMODE(infos[src].st_mode),
                             "sourceUID": infos[src].st_uid, "sourceGID": infos[src].st_gid})
        for src in binaries:
            dst = stage / "bin" / src.name
            shutil.copyfile(src, dst)
            os.chmod(dst, 0o600)
            manifest.append({"path": "bin/" + src.name, "sha256": digest(dst),
                             "sourceMode": stat.S_IMODE(infos[src].st_mode),
                             "sourceUID": infos[src].st_uid, "sourceGID": infos[src].st_gid})
        check()
        # Detect external writers/replacements during the snapshot. SQLite
        # read-only backup may update shared-memory bookkeeping; ignore
        # sidecar mtime but require main DB and WAL stability.
        after = {p.name for p in dbdir.iterdir()}
        if after - {p.name for p in files}:
            raise ValueError("new files appeared during snapshot")
        for src, old in infos.items():
            if src.name.endswith("-shm"):
                continue
            new = regular(src)
            if (new.st_dev, new.st_ino, new.st_size, new.st_mtime_ns) != (old.st_dev, old.st_ino, old.st_size, old.st_mtime_ns):
                raise ValueError("snapshot source changed during capture")
        report = {"state": "cold_snapshot_verified", "platform": platform.machine(),
                  "files": manifest, "installed": False, "automaticRestore": False}
        (stage / "SNAPSHOT.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
        os.chmod(stage / "SNAPSHOT.json", 0o600)
        # All data is validated first. Create the final directory exclusively.
        final.mkdir(mode=0o700)
        try:
            for child in stage.iterdir():
                target = final / child.name
                if child.is_dir():
                    shutil.copytree(child, target)
                else:
                    shutil.copyfile(child, target)
                    os.chmod(target, 0o600)
            for directory, _, names in os.walk(final, topdown=False):
                for name in names:
                    with open(Path(directory) / name, "rb") as fd:
                        os.fsync(fd.fileno())
                fd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
                try:
                    os.fsync(fd)
                finally:
                    os.close(fd)
            fd = os.open(parent, os.O_RDONLY | os.O_DIRECTORY)
            try:
                os.fsync(fd)
            finally:
                os.close(fd)
        except Exception:
            shutil.rmtree(final)
            raise
        return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-dir", type=Path, required=True, help="existing 1Panel InstallDir")
    parser.add_argument("--snapshot", type=Path, required=True)
    parser.add_argument("--confirm-all-writers-stopped", action="store_true")
    args = parser.parse_args()
    if os.geteuid() != 0 or not args.confirm_all_writers_stopped:
        parser.error("root and explicit maintenance-window confirmation required")
    try:
        report = snapshot(args.base_dir, args.snapshot)
    except (OSError, ValueError, sqlite3.Error, subprocess.SubprocessError) as exc:
        parser.exit(1, "Cold snapshot failed: " + str(exc) + "\n")
    # Database paths and content are not printed; keep the manifest private.
    print(json.dumps({"state": report["state"], "files": len(report["files"]),
                      "installed": False, "automaticRestore": False}))


if __name__ == "__main__":
    main()
