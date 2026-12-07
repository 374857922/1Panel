#!/usr/bin/env python3
"""Apply a verified staged offline upgrade or roll back from a cold snapshot.

Operates strictly during an administrator-controlled maintenance window after
all 1Panel and Fleet services are stopped. Never starts services automatically.
"""
import argparse
import hashlib
import json
import os
import re
import shutil
import sqlite3
import stat
import struct
import subprocess
import tempfile
from contextlib import closing
from pathlib import Path

SERVICES = ("fleet-agent.service", "1panel-core.service", "1panel-agent.service")
BINARIES = (
    Path("/usr/local/bin/1panel-core"),
    Path("/usr/local/bin/1panel-agent"),
    Path("/usr/local/sbin/fleet-agent"),
)
MANDATORY_DBS = {"core.db", "agent.db", "task.db", "alert.db"}
DIGEST_RE = re.compile(r"[0-9a-f]{64}")
NAME_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,100}")
ELF_MACHINES = {"amd64": 62, "arm64": 183}


def file_hash(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def ensure_regular(path):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or path.resolve(strict=True) != path:
        raise ValueError("unsafe regular file path: " + str(path))
    return info


def verify_elf(path, arch):
    if arch not in ELF_MACHINES:
        raise ValueError("unsupported architecture: " + str(arch))
    with path.open("rb") as f:
        header = f.read(20)
    if len(header) != 20 or header[:6] != b"\x7fELF\x02\x01":
        raise ValueError("binary is not a 64-bit little-endian ELF: " + path.name)
    if struct.unpack_from("<H", header, 18)[0] != ELF_MACHINES[arch]:
        raise ValueError("binary ELF architecture mismatch: " + path.name)


def sqlite_quick_check(path):
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=5)) as conn:
        result = conn.execute("PRAGMA quick_check").fetchall()
        if result != [("ok",)]:
            raise ValueError("SQLite integrity check failed: " + path.name)


def quiescent():
    for unit in SERVICES:
        result = subprocess.run(
            ["systemctl", "show", unit, "--no-pager", "--property=LoadState,ActiveState,MainPID"],
            check=True,
            capture_output=True,
            text=True,
            timeout=15,
        )
        fields = dict(line.split("=", 1) for line in result.stdout.splitlines() if "=" in line)
        if fields.get("LoadState") != "loaded" or fields.get("ActiveState") != "inactive" or fields.get("MainPID") != "0":
            raise ValueError("service is not loaded and inactive: " + unit)


def fsync_dir(directory):
    fd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def atomic_replace_file(src, dst, mode, uid=None, gid=None):
    dst_parent = dst.parent.resolve(strict=True)
    if dst_parent != dst.parent:
        raise ValueError("unsafe destination parent: " + str(dst))
    fd, tmp_name = tempfile.mkstemp(prefix=".fleet-tx-", dir=dst_parent)
    tmp = Path(tmp_name)
    try:
        with os.fdopen(fd, "wb") as out, src.open("rb") as inp:
            shutil.copyfileobj(inp, out, length=1024 * 1024)
            out.flush()
            os.fsync(out.fileno())
        os.chmod(tmp, mode)
        if uid is not None and gid is not None and os.geteuid() == 0:
            os.chown(tmp, uid, gid)
        os.replace(tmp, dst)
        fsync_dir(dst_parent)
    except Exception:
        if tmp.exists():
            tmp.unlink()
        raise


def verify_snapshot_manifest(snapshot_dir, mandatory=MANDATORY_DBS):
    snap = snapshot_dir.resolve(strict=True)
    if not snap.is_dir():
        raise ValueError("snapshot directory does not exist")
    manifest_path = snap / "SNAPSHOT.json"
    ensure_regular(manifest_path)
    report = json.loads(manifest_path.read_text(encoding="utf-8"))
    if report.get("state") != "cold_snapshot_verified" or not isinstance(report.get("files"), list):
        raise ValueError("invalid cold snapshot manifest")
    dbs = {}
    bins = {}
    for entry in report["files"]:
        rel = entry.get("path", "")
        expected = entry.get("sha256", "")
        mode = entry.get("sourceMode")
        uid = entry.get("sourceUID")
        gid = entry.get("sourceGID")
        if not DIGEST_RE.fullmatch(expected) or not isinstance(mode, int):
            raise ValueError("invalid snapshot manifest entry")
        if rel.startswith("db/"):
            name = rel[3:]
            if not re.fullmatch(r"[A-Za-z0-9_.-]+\.db", name) or name in dbs:
                raise ValueError("invalid snapshot database entry: " + rel)
            p = snap / "db" / name
            ensure_regular(p)
            if file_hash(p) != expected:
                raise ValueError("snapshot database checksum mismatch: " + name)
            sqlite_quick_check(p)
            dbs[name] = {"path": p, "sha256": expected, "mode": mode, "uid": uid, "gid": gid}
        elif rel.startswith("bin/"):
            name = rel[4:]
            if not NAME_RE.fullmatch(name) or name in bins:
                raise ValueError("invalid snapshot binary entry: " + rel)
            p = snap / "bin" / name
            ensure_regular(p)
            if file_hash(p) != expected:
                raise ValueError("snapshot binary checksum mismatch: " + name)
            bins[name] = {"path": p, "sha256": expected, "mode": mode, "uid": uid, "gid": gid}
        else:
            raise ValueError("unexpected snapshot manifest path: " + rel)
    if not mandatory <= set(dbs):
        raise ValueError("snapshot missing mandatory native databases")
    return snap, report, dbs, bins


def verify_staged_bundle(stage_dir, arch, binary_names):
    stage = stage_dir.resolve(strict=True)
    if not stage.is_dir():
        raise ValueError("staged bundle directory does not exist")
    sums_path = stage / "SHA256SUMS"
    build_info_path = stage / "BUILD-INFO"
    ensure_regular(sums_path)
    ensure_regular(build_info_path)

    manifest = {}
    for line in sums_path.read_text(encoding="ascii").splitlines():
        digest, sep, name = line.partition("  ")
        if not sep or not DIGEST_RE.fullmatch(digest) or not NAME_RE.fullmatch(name) or name in manifest:
            raise ValueError("invalid staged SHA256SUMS entry")
        manifest[name] = digest

    info = {}
    for line in build_info_path.read_text(encoding="ascii").splitlines():
        key, sep, value = line.partition("=")
        if not sep or key in info:
            raise ValueError("invalid staged BUILD-INFO entry")
        info[key] = value
    if set(info) != {"revision", "platform", "kvm_sha256"} or info["platform"] != "linux/" + arch:
        raise ValueError("staged bundle platform mismatch")

    staged = {}
    for name in binary_names:
        if name not in manifest:
            raise ValueError("staged bundle missing binary: " + name)
        p = stage / name
        ensure_regular(p)
        if file_hash(p) != manifest[name]:
            raise ValueError("staged binary checksum mismatch: " + name)
        verify_elf(p, arch)
        staged[name] = {"path": p, "sha256": manifest[name]}
    return stage, info, staged


def write_transaction_record(snapshot_dir, record):
    fd, tmp_name = tempfile.mkstemp(prefix=".fleet-tx-state-", dir=snapshot_dir)
    tmp = Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as out:
            out.write(json.dumps(record, indent=2) + "\n")
            out.flush()
            os.fsync(out.fileno())
        os.chmod(tmp, 0o600)
        os.replace(tmp, snapshot_dir / "TRANSACTION.json")
        fsync_dir(snapshot_dir)
    except Exception:
        if tmp.exists():
            tmp.unlink()
        raise


def apply_upgrade(stage_dir, snapshot_dir, arch, check=quiescent, binaries=BINARIES, installer=atomic_replace_file, mandatory=MANDATORY_DBS):
    check()
    binary_paths = [Path(p) for p in binaries]
    binary_names = [p.name for p in binary_paths]
    snap, _, _, snap_bins = verify_snapshot_manifest(snapshot_dir, mandatory)
    for name in binary_names:
        if name not in snap_bins:
            raise ValueError("cold snapshot missing binary: " + name)
    _, build_info, staged_bins = verify_staged_bundle(stage_dir, arch, binary_names)

    # Confirm live binaries still match the cold snapshot (no stale snapshot drift).
    for live in binary_paths:
        ensure_regular(live)
        if file_hash(live) != snap_bins[live.name]["sha256"]:
            raise ValueError("live binary drifted from cold snapshot: " + live.name)

    replaced = []
    try:
        for live in binary_paths:
            snap_meta = snap_bins[live.name]
            staged = staged_bins[live.name]
            replaced.append(live)
            installer(staged["path"], live, snap_meta["mode"], snap_meta["uid"], snap_meta["gid"])
            if file_hash(live) != staged["sha256"]:
                raise ValueError("installed binary verification failed: " + live.name)
    except Exception:
        # Automatically compensate any already-replaced binaries from the verified cold snapshot.
        for live in reversed(replaced):
            snap_meta = snap_bins[live.name]
            atomic_replace_file(snap_meta["path"], live, snap_meta["mode"], snap_meta["uid"], snap_meta["gid"])
        raise

    check()
    record = {
        "state": "upgrade_applied",
        "platform": build_info["platform"],
        "revision": build_info["revision"],
        "binaries": [{"name": live.name, "sha256": staged_bins[live.name]["sha256"]} for live in binary_paths],
        "automaticStart": False,
    }
    write_transaction_record(snap, record)
    return record


def rollback_upgrade(snapshot_dir, base_dir, check=quiescent, binaries=BINARIES, mandatory=MANDATORY_DBS):
    check()
    base = Path(base_dir).resolve(strict=True)
    dbdir = base / "1panel" / "db"
    if not dbdir.is_dir() or dbdir.resolve(strict=True) != dbdir:
        raise ValueError("invalid 1Panel database directory")

    binary_paths = [Path(p) for p in binaries]
    snap, _, snap_dbs, snap_bins = verify_snapshot_manifest(snapshot_dir, mandatory)
    for live in binary_paths:
        if live.name not in snap_bins:
            raise ValueError("cold snapshot missing binary: " + live.name)
        ensure_regular(live)

    # Refuse unexpected or symlinked files inside the live database directory.
    allowed_live = {
        name + suffix for name in snap_dbs for suffix in ("", "-wal", "-shm", "-journal")
    }
    for item in sorted(dbdir.iterdir()):
        if item.name not in allowed_live:
            raise ValueError("unrecognized file in live database directory: " + item.name)
        ensure_regular(item)

    # Restore databases atomically and clear stale WAL/SHM/journal sidecars first.
    for name, meta in sorted(snap_dbs.items()):
        check()
        live_db = dbdir / name
        for suffix in ("-wal", "-shm", "-journal"):
            sidecar = dbdir / (name + suffix)
            if os.path.lexists(sidecar):
                ensure_regular(sidecar)
                sidecar.unlink()
        atomic_replace_file(meta["path"], live_db, meta["mode"], meta["uid"], meta["gid"])
        if file_hash(live_db) != meta["sha256"]:
            raise ValueError("restored database checksum mismatch: " + name)
        sqlite_quick_check(live_db)

    # Restore binaries atomically from the cold snapshot.
    for live in binary_paths:
        check()
        meta = snap_bins[live.name]
        atomic_replace_file(meta["path"], live, meta["mode"], meta["uid"], meta["gid"])
        if file_hash(live) != meta["sha256"]:
            raise ValueError("restored binary checksum mismatch: " + live.name)

    check()
    record = {
        "state": "cold_snapshot_restored",
        "restoredDatabases": sorted(snap_dbs),
        "restoredBinaries": [live.name for live in binary_paths],
        "automaticStart": False,
    }
    write_transaction_record(snap, record)
    return record


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    p_apply = sub.add_parser("apply", help="install staged binaries after verifying cold snapshot")
    p_apply.add_argument("--stage", type=Path, required=True)
    p_apply.add_argument("--snapshot", type=Path, required=True)
    p_apply.add_argument("--arch", required=True, choices=("amd64", "arm64"))
    p_apply.add_argument("--confirm-all-writers-stopped", action="store_true")

    p_rb = sub.add_parser("rollback", help="restore databases and binaries from verified cold snapshot")
    p_rb.add_argument("--snapshot", type=Path, required=True)
    p_rb.add_argument("--base-dir", type=Path, required=True)
    p_rb.add_argument("--confirm-all-writers-stopped", action="store_true")

    args = parser.parse_args()
    if os.geteuid() != 0 or not args.confirm_all_writers_stopped:
        parser.error("root and explicit maintenance-window confirmation required")
    try:
        if args.command == "apply":
            report = apply_upgrade(args.stage, args.snapshot, args.arch)
        else:
            report = rollback_upgrade(args.snapshot, args.base_dir)
    except (OSError, ValueError, sqlite3.Error, subprocess.SubprocessError) as exc:
        parser.exit(1, "Native maintenance transaction failed: " + str(exc) + "\n")
    print(json.dumps(report))


if __name__ == "__main__":
    main()
