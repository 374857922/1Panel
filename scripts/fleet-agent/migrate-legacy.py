#!/usr/bin/env python3
"""Local, root-only bridge from a reviewed legacy 1Panel layout to a signed Fleet release."""
import argparse
import fcntl
import hashlib
import importlib.util
import json
import os
import platform
import re
import subprocess
import sys
import sqlite3
import stat
import shutil
import tarfile
import tempfile
from contextlib import closing
from pathlib import Path

HERE = Path(__file__).resolve().parent
TARGET = "v0.1.3-fleet-beta.4"
TRUST = "e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391"
HEX = re.compile(r"[0-9a-f]{64}")
PY = "/usr/bin/python3"
HOST_MARKER = Path("/var/lib/1panel-fleet-legacy-migration")
DATA_OWNER = 0
DATA_BASE = None
DATA_RUNNER = None

def path_is_relative_to(path, base):
    """Path.is_relative_to equivalent for vendor-maintained Python 3.7."""
    try:
        path.relative_to(base)
        return True
    except ValueError:
        return False


def load(directory, name):
    spec = importlib.util.spec_from_file_location(name, directory / (name + ".py"))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod

def protected(path, private=False, file=False):
    path = Path(path)
    if not path.is_absolute() or path.resolve(strict=True) != path:
        raise ValueError("absolute, non-symlink path required: " + str(path))
    for parent in path.parents:
        st = parent.stat()
        if st.st_uid != 0 or st.st_mode & 0o022:
            raise ValueError("untrusted parent: " + str(parent))
    st = path.stat()
    if st.st_uid != 0 or st.st_mode & 0o022:
        raise ValueError("untrusted path: " + str(path))
    if file:
        if not path.is_file() or st.st_nlink != 1:
            raise ValueError("regular file required: " + str(path))
    elif not path.is_dir() or (private and st.st_mode & 0o777 != 0o700):
        raise ValueError("protected directory required: " + str(path))
    return path

def data_protected(path, file=False):
    path = Path(path)
    if DATA_OWNER and DATA_BASE is not None and (path == DATA_BASE or path_is_relative_to(path, DATA_BASE / "1panel")):
        DATA_RUNNER.validate_data_path(DATA_BASE, path, DATA_OWNER, file=file)
        return path
    return protected(path, file=file)

def run(*args, timeout=900):
    # stderr is intentionally retained for the local administrator.
    return subprocess.run([str(x) for x in args], check=True, text=True,
                          stdout=subprocess.PIPE, timeout=timeout).stdout


def literal_control(path):
    """Read only known scalar assignments; never source 1pctl or print credentials."""
    values = {}
    for line in protected(path, file=True).read_text(encoding="utf-8").splitlines():
        m = re.fullmatch(r"(BASE_DIR|ORIGINAL_PORT|ORIGINAL_VERSION)=(.*)", line.strip())
        if not m:
            continue
        name, value = m.groups()
        if name in values:
            raise ValueError("duplicate 1pctl assignment: " + name)
        if len(value) >= 2 and value[0] == value[-1] and value[0] in ("'", '"'):
            value = value[1:-1]
        if not re.fullmatch(r"[A-Za-z0-9_./ +:-]+", value):
            raise ValueError("nonliteral 1pctl assignment: " + name)
        values[name] = value
    return values

def live_database(runner, unit, name):
    """Identify the actual database from the running service's open descriptors."""
    state = runner.service_state(unit)
    pid = int(state.get("MainPID", "0"))
    if state.get("ActiveState") != "active" or pid <= 0:
        raise ValueError("database owner is not running: " + unit)
    global DATA_BASE
    found = {}
    for fd in Path("/proc/%d/fd" % pid).iterdir():
        try:
            target = Path(os.readlink(fd))
        except FileNotFoundError:
            continue
        if target.is_absolute() and target.name == name and target.parent.name == "db":
            try:
                st = fd.stat()
            except FileNotFoundError:
                continue
            found[target] = (st.st_dev, st.st_ino)
    if len(found) != 1:
        raise ValueError("cannot uniquely identify live " + name + " from " + unit)
    db, identity = next(iter(found.items()))
    if db.parent.parent.name != "1panel":
        raise ValueError("unsupported native database layout")
    base = db.parents[2]
    if DATA_BASE is not None and DATA_BASE != base:
        raise ValueError("live data base changed")
    DATA_BASE = base
    if not DATA_OWNER:
        st = base.lstat()
        if st.st_uid != 0:
            raise ValueError("InstallDir " + str(base) + " belongs to UID " + str(st.st_uid)
                             + "; only if this is a fully trusted root-equivalent administrator, repeat with --trusted-base-owner " + str(st.st_uid))
    db = data_protected(db, file=True)
    st = db.stat()
    if (st.st_dev, st.st_ino) != identity:
        raise ValueError("live database descriptor differs from on-disk file")
    return db

def read_settings(db, keys):
    result = {}
    with closing(sqlite3.connect(db.as_uri()+"?mode=ro", uri=True, timeout=5)) as conn:
        conn.execute("PRAGMA query_only=ON")
        for key in keys:
            rows = conn.execute("SELECT value FROM settings WHERE key=? LIMIT 2", (key,)).fetchall()
            if len(rows) > 1:
                raise ValueError("duplicate native setting: " + key)
            if rows:
                result[key] = str(rows[0][0])
    return result

def discover(runner, requested_base, requested_port):
    core = runner.service_state("1panel-core.service").get("LoadState") != "not-found"
    agentdb = live_database(runner, "1panel-agent.service", "agent.db")
    base = agentdb.parents[2]
    if core and live_database(runner, "1panel-core.service", "core.db").parents[2] != base:
        raise ValueError("Core and Agent are using different database directories")
    control = literal_control(Path("/usr/local/bin/1pctl"))
    if "BASE_DIR" not in control or Path(control["BASE_DIR"]) != base:
        raise ValueError("1pctl BASE_DIR differs from live database; review dev configuration before migration")
    if requested_base is not None and requested_base != base:
        raise ValueError("requested base differs from actual running database")
    db = base / "1panel" / "db" / ("core.db" if core else "agent.db")
    if DATA_OWNER:
        runner.check_data_tree({"baseDir": base, "trustedBaseOwner": DATA_OWNER})
    settings = read_settings(db, ("ServerPort", "SystemVersion"))
    port = 0
    if core:
        raw = settings.get("ServerPort", "")
        if not raw.isdecimal() or not 0 < int(raw) <= 65535:
            raise ValueError("cannot identify Core ServerPort from live database")
        port = int(raw)
        if control.get("ORIGINAL_PORT") != raw:
            raise ValueError("1pctl port differs from live database; review configuration")
    if requested_port is not None and requested_port != port:
        raise ValueError("requested port differs from actual database configuration")
    return base, port, {"systemVersion": settings.get("SystemVersion", ""),
                        "scriptVersion": control.get("ORIGINAL_VERSION", "")}

def verify_live_paths(runner, cfg):
    base = cfg["baseDir"]
    for unit, name in (("1panel-agent.service", "agent.db"), ("1panel-core.service", "core.db")):
        if name == "core.db" and cfg["role"] != "core":
            continue
        if live_database(runner, unit, name) != base / "1panel" / "db" / name:
            raise ValueError("running service opened unexpected database: " + unit)

def configuration_roots(base, services, runner):
    """Discover paths while the original service processes are alive."""
    roots = [Path("/etc/1panel"), Path("/usr/local/bin/1pctl"),
             base / "1panel" / "conf", base / "1panel" / "secret"]
    for unit in services:
        for prop in ("FragmentPath", "DropInPaths"):
            raw = runner.systemctl("show", unit, "-p", prop, "--value").strip()
            if raw:
                for entry in raw.split():
                    if not entry.startswith("/"):
                        raise ValueError("unsupported systemd path")
                    roots.append(Path(entry))
    # Core CA may be in a custom location. Read only that variable from
    # the running process; never log the full environment.
    if "1panel-core.service" in services:
        pid = int(runner.service_state("1panel-core.service")["MainPID"])
        env = Path("/proc/%d/environ" % pid).read_bytes().split(b"\0")
        for item in env:
            if item.startswith(b"PANEL_FLEET_CA_DIR="):
                ca = Path(os.fsdecode(item.split(b"=", 1)[1]))
                if not ca.is_absolute() or len(ca.parts) < 4:
                    raise ValueError("unsafe or overly broad Core CA backup path")
                roots.append(ca)
    roots = sorted(set(roots))
    return [p for p in roots if not any(q in p.parents for q in roots)]


def save_config_backup(work, roots):
    """Capture after stopping writers; never dereference links or archive sockets."""
    out = work / "configuration.tar"
    def filter_entry(info):
        # Never dereference symlinks or include sockets / device nodes.
        if info.isdir() or info.isfile() or info.issym() or info.islnk():
            return info
        return None
    with out.open("xb") as stream:
        with tarfile.open(fileobj=stream, mode="w", dereference=False) as tar:
            for path in roots:
                if not os.path.lexists(path):
                    continue
                if path == work or path in work.parents:
                    raise ValueError("configuration root contains migration workspace")
                data_protected(path, file=path.is_file())
                tar.add(path, arcname=str(path).lstrip("/"), filter=filter_entry)
        stream.flush()
        os.fsync(stream.fileno())
    return out

def configuration_members(tar, roots):
    """Validate every archive path before reading or writing any destination."""
    seen = set()
    entries = []
    for item in tar:
        path = Path("/") / item.name
        if (not item.name or item.name.startswith("/") or ".." in Path(item.name).parts
                or str(path).lstrip("/") != item.name or path in seen
                or not any(path == root or root in path.parents for root in roots)):
            raise ValueError("unsafe configuration archive path")
        if not (item.isdir() or item.isfile() or item.issym() or item.islnk()):
            raise ValueError("unsupported configuration archive member")
        seen.add(path)
        entries.append((path, item))
    return entries

def restore_configuration(work, runner, tx, check):
    """Restore original regular files only; never extractall or follow symlinks.
    Changed links or directory metadata require operator recovery; new files are
    preserved, not silently removed. Full VM restore remains authoritative.
    """
    metadata = runner.read_json(work / "configuration.json")
    archive = protected(work / "configuration.tar", file=True)
    if tx.file_hash(archive) != metadata["sha256"]:
        raise ValueError("configuration backup checksum differs")
    roots = [Path(x) for x in metadata["roots"]]
    if not roots or any(not p.is_absolute() or len(p.parts) < 3 or ".." in p.parts for p in roots):
        raise ValueError("invalid configuration root list")
    check()
    with tarfile.open(archive, "r:") as tar:
        entries = configuration_members(tar, roots)
        # Fail closed for link/layout changes, before touching any file.
        for path, item in entries:
            if item.isdir():
                st = data_protected(path).stat()
                if (st.st_uid, st.st_gid, stat.S_IMODE(st.st_mode)) != (item.uid, item.gid, item.mode):
                    raise ValueError("configuration directory metadata differs: " + str(path))
            elif item.issym():
                data_protected(path.parent)
                if not path.is_symlink() or os.readlink(path) != item.linkname:
                    raise ValueError("configuration symlink changed: " + str(path))
            elif item.islnk():
                raise ValueError("configuration hardlink restore requires operator")
            else:
                data_protected(path.parent)
                if os.path.lexists(path):
                    data_protected(path, file=True)
        # Prepare verified source bytes on private disk, then atomically replace.
        with tempfile.TemporaryDirectory(prefix="restore-config-", dir=work) as tmp:
            prepared = []
            for idx, (path, item) in enumerate(entries):
                if not item.isfile():
                    continue
                source = Path(tmp) / str(idx)
                with tar.extractfile(item) as inp, source.open("xb") as out:
                    shutil.copyfileobj(inp, out, 1024 * 1024)
                    out.flush()
                    os.fsync(out.fileno())
                if source.stat().st_size != item.size:
                    raise ValueError("configuration backup truncated")
                prepared.append((path, item, source, tx.file_hash(source)))
            check()
            for path, item, source, digest in prepared:
                if os.path.lexists(path):
                    st = data_protected(path, file=True).stat()
                    if (tx.file_hash(path) == digest and
                            (st.st_uid, st.st_gid, stat.S_IMODE(st.st_mode)) == (item.uid, item.gid, item.mode)):
                        continue
                tx.atomic_replace_file(source, path, item.mode, item.uid, item.gid)
                if tx.file_hash(path) != digest:
                    raise ValueError("configuration restore verification failed")
    check()
    runner.systemctl("daemon-reload")

def existing_transaction(runner, work):
    marker = protected(HOST_MARKER, private=True)
    owner = runner.read_json(marker / "work.json")
    if owner != {"work": str(work)}:
        raise ValueError("workspace does not own host migration reservation")
    return runner.read_json(work / "migration.json")

def recovery_state(state, mode):
    if mode == "restart":
        allowed = {"stopping", "snapshotting", "backing_up_configuration", "pre_apply_restart_required"}
    elif mode == "provision":
        allowed = {"provisioning", "provisioning_incomplete_operator_required"}
    else:
        allowed = {"applying", "verifying", "rolling_back", "recovery_required"}
    if state not in allowed:
        raise ValueError("recovery mode not permitted for phase: " + state)

def recover(a, runner, tx, work, archive, manifest, key, arch):
    journal = existing_transaction(runner, work)
    phase = journal["state"]
    recovery_state(phase, a.recover)
    if not a.confirm_full_backup or not a.confirm_writers_isolated:
        raise ValueError("recovery requires fresh restore point and writer isolation")
    if journal["digest"] != a.sha256 or journal["target"] != TARGET:
        raise ValueError("recovery target differs from transaction")
    global DATA_BASE
    if journal.get("trustedBaseOwner", 0) != DATA_OWNER:
        raise ValueError("recovery requires the same trusted base owner UID as original transaction")
    DATA_BASE = Path(journal["baseDir"])
    base = data_protected(DATA_BASE)
    cfg = {"role": journal["role"], "baseDir": base, "corePort": journal["corePort"],
           "trustedBaseOwner": DATA_OWNER}
    if DATA_OWNER:
        cfg["_dataIdentity"] = journal["dataIdentity"]
    runner.check_data_tree(cfg)
    services, bins, mandatory = runner.components(cfg["role"])
    if cfg["role"] == "core" and "fleet-agent" not in journal["source"]["binaries"]:
        services.remove("fleet-agent.service")
        bins.remove(Path("/usr/local/sbin/fleet-agent"))
    if set(journal["source"]["binaries"]) != {b.name for b in bins}:
        raise ValueError("journal component layout differs")
    if a.recover == "restart":
        absent_updater(runner)
        if inventory(tx, runner, base, bins) != journal["source"]:
            raise ValueError("pre-apply restart refused: legacy fingerprints changed")
        runner.start_services(services)
        runner.health(cfg, services, bins, journal["source"]["binaries"])
        verify_live_paths(runner, cfg)
        runner.durable_json(work / "migration.json", dict(journal, state="rejected_services_restored"))
        return
    # Fresh extraction + signature verification; never trust stale stage files.
    scratch = Path(tempfile.mkdtemp(prefix="recovery-", dir=work))
    universal, stage, staged = verified_stage(a, scratch, archive, manifest, key, arch)
    if staged["revision"] != journal["revision"]:
        raise ValueError("signed revision differs from transaction")
    _, _, expected = tx.verify_staged_bundle(stage, arch, [b.name for b in bins])
    old_hashes = journal["source"]["binaries"]
    hashes = {name: item["sha256"] for name, item in expected.items()}
    backup = work / "snapshot"
    _, _, dbs, old = tx.verify_snapshot_manifest(backup, mandatory)
    if {name: item["sha256"] for name, item in old.items()} != old_hashes:
        raise ValueError("snapshot binary fingerprints differ from journal")
    baseline = runner.snapshot_catalog(dbs)
    if baseline != journal["source"]["schemas"]:
        raise ValueError("snapshot schema differs from journal")
    def record(state):
        runner.durable_json(work / "migration.json", dict(journal, state=state))
    for binary in bins:
        if tx.file_hash(protected(binary, file=True)) not in (old_hashes[binary.name], hashes[binary.name]):
            raise ValueError("unexpected live binary during recovery")
    if a.recover == "rollback":
        if not a.confirm_rollback_data_loss:
            raise ValueError("explicit cold rollback data-loss confirmation required")
        absent_updater(runner)
        record("rolling_back")
        runner.stop_services(services)
        tx.rollback_upgrade(backup, base, check=lambda: runner.maintenance_check(cfg, services),
                            binaries=bins, mandatory=mandatory)
        restore_configuration(work, runner, tx, lambda: runner.maintenance_check(cfg, services))
        runner.check_data_tree(cfg)
        runner.start_services(services)
        runner.health(cfg, services, bins, old_hashes)
        verify_live_paths(runner, cfg)
        runner.verify_live_catalog(cfg, baseline, exact=True)
        record("rolled_back")
        return
    # Provisioning can be resumed only if every installed binary is the new
    # verified version. Never downgrade the database after provisioning began.
    if any(tx.file_hash(b) != hashes[b.name] for b in bins):
        raise ValueError("new native components not fully installed")
    if runner.service_state("fleet-updater.timer").get("LoadState") != "not-found":
        runner.systemctl("disable", "--now", "fleet-updater.timer")
    updater_state = runner.service_state("fleet-updater.service")
    if updater_state.get("LoadState") != "not-found" and updater_state.get("ActiveState") != "inactive":
        raise ValueError("updater service must be inactive; never interrupt active job")
    for location in (Path("/var/lib/1panel-fleet-upgrade-jobs"), Path("/var/lib/1panel-fleet-upgrade-work")):
        if os.path.lexists(location) and any(protected(location, private=True).iterdir()):
            raise ValueError("existing managed upgrade transaction; use managed recovery")
    record("provisioning")
    runner.start_services(services)
    runner.health(cfg, services, bins, hashes)
    verify_live_paths(runner, cfg)
    runner.verify_live_catalog(cfg, baseline)
    provision = provision_args(universal, cfg, key)
    run(*provision)
    finish_provision(runner, cfg, services, bins, hashes, baseline, provision, key, archive, manifest)
    record("local_verified")


def layout(runner, base, port):
    core = runner.service_state("1panel-core.service")
    fleet = runner.service_state("fleet-agent.service")
    role = "agent" if core.get("LoadState") == "not-found" else "core"
    if (role == "core") != (0 < port <= 65535):
        raise ValueError("Core requires its actual loopback port; agent requires port 0")
    services, bins, mandatory = runner.components(role)
    if role == "core" and fleet.get("LoadState") == "not-found":
        services.remove("fleet-agent.service")
        bins.remove(Path("/usr/local/sbin/fleet-agent"))
    for unit, binary in zip(services, bins):
        state = runner.service_state(unit)
        if state.get("LoadState") != "loaded" or state.get("ActiveState") != "active":
            raise ValueError("unsupported or inactive service: " + unit)
        protected(binary, file=True)
        pid = int(state.get("MainPID", "0"))
        if pid <= 0 or os.readlink("/proc/%d/exe" % pid) != str(binary):
            raise ValueError("running executable differs: " + unit)
    dbdir = data_protected(base / "1panel" / "db")
    if role == "agent" and os.path.lexists(dbdir / "core.db"):
        raise ValueError("agent contains Core database")
    for name in mandatory:
        data_protected(dbdir / name, file=True)
    if role == "agent" and os.path.lexists("/etc/1panel/fleet-agent/core-revoked"):
        raise ValueError("locally revoked pairing")
    return role, services, bins, mandatory

def reserve_host(marker, work, durable_json):
    protected(marker.parent)
    try:
        marker.mkdir(mode=0o700)
    except FileExistsError:
        raise ValueError("legacy migration already reserved; inspect host marker")
    durable_json(marker / "work.json", {"work": str(work)})


def absent_updater(runner):
    for path in (runner.CONFIG, Path(runner.UPDATER),
                 Path("/var/lib/1panel-fleet-upgrade-work"),
                 Path("/var/lib/1panel-fleet-upgrade-jobs")):
        if os.path.lexists(path):
            raise ValueError("existing updater state; use managed upgrade or recover: " + str(path))
    for unit in ("fleet-updater.service", "fleet-updater.timer"):
        if runner.service_state(unit).get("LoadState") != "not-found":
            raise ValueError("existing updater unit: " + unit)

def inventory(tx, runner, base, bins):
    dbdir = base / "1panel" / "db"
    return {"binaries": {p.name: tx.file_hash(p) for p in bins},
            "schemas": {p.name: runner.sqlite_catalog(data_protected(p, file=True))
                        for p in sorted(dbdir.glob("*.db"))}}

def require_review(review, actual):
    if review != actual:
        raise ValueError("legacy binary/schema fingerprint differs from reviewed clone")

def provision_args(universal, cfg, key):
    args = [PY, HERE / "install-updater.py", "--stage", universal,
            "--role", cfg["role"], "--base-dir", cfg["baseDir"],
            "--current-version", TARGET, "--public-key", key,
            "--confirm-trusted-stage", "--defer-timer"]
    if cfg.get("trustedBaseOwner"):
        args += ["--trusted-base-owner", str(cfg["trustedBaseOwner"])]
    if cfg["role"] == "core":
        args += ["--core-port", str(cfg["corePort"]), "--offline"]
    return args

def verified_stage(a, work, archive, manifest, key, arch):
    universal, cache, stage = (work / n for n in ("universal", "cache", "native"))
    run(PY, HERE / "verify-offline.py", archive, "--sha256", a.sha256,
        "--arch", arch, "--stage", universal)
    cache.mkdir(mode=0o700)
    verifier = universal / ("fleet-updater-linux-" + arch)
    args = [verifier, "-cache", cache, "-pubkey-file", key]
    imported = json.loads(run(*args, "-manifest", manifest, "-archive", archive, "import"))
    staged = json.loads(run(*args, "-digest", a.sha256, "-stage", stage, "stage"))
    if (imported.get("version") != TARGET or staged.get("version") != TARGET
            or staged.get("state") != "verified_staged"
            or imported.get("revision") != staged.get("revision")):
        raise ValueError("signed target does not match reviewed bridge release")
    return universal, stage, staged

def finish_provision(runner, cfg, services, bins, hashes, baseline, provision, key, archive, manifest):
    runner.check_data_tree(cfg)
    run(*provision, "--apply")
    runner.stop_services(services)
    runner.check_data_tree(cfg)
    runner.start_services(services)
    runner.health(cfg, services, bins, hashes)
    verify_live_paths(runner, cfg)
    runner.verify_live_catalog(cfg, baseline)
    pub = (Path("/etc/1panel/fleet-release.pub") if cfg["role"] == "core"
           else Path("/etc/1panel/fleet-agent/update.pub"))
    run(runner.UPDATER, "-cache", "/var/lib/1panel-fleet-releases",
        "-pubkey-file", pub, "-manifest", manifest, "-archive", archive, "import")
    for name in ("1panel-fleet-upgrade-jobs", "1panel-fleet-upgrade-work"):
        if any(protected(Path("/var/lib") / name, private=True).iterdir()):
            raise ValueError("unexpected queued upgrade during migration")
    runner.systemctl("enable", "--now", "fleet-updater.timer")


def migrate(a):
    global DATA_OWNER, DATA_BASE, DATA_RUNNER
    DATA_BASE = None
    DATA_OWNER = a.trusted_base_owner
    if not 0 <= DATA_OWNER < 2**32-1:
        raise ValueError("invalid trusted base owner UID")
    if os.geteuid() != 0:
        raise ValueError("root required")
    os.umask(0o077)
    protected(HERE)
    for name in ("fleet-updater-runner", "native-upgrade-snapshot",
                 "native-upgrade-transaction", "verify-offline", "install-updater"):
        protected(HERE / (name + ".py"), file=True)
    runner = load(HERE, "fleet-updater-runner")
    DATA_RUNNER = runner
    snap = load(HERE, "native-upgrade-snapshot")
    tx = load(HERE, "native-upgrade-transaction")
    installer = load(HERE, "install-updater")
    if a.doctor:
        absent_updater(runner)
        if os.path.lexists(HOST_MARKER):
            raise ValueError("previous migration reservation exists; inspect it")
        base, port, legacy = discover(runner, a.base_dir, a.core_port)
        role, services, bins, mandatory = layout(runner, base, port)
        cfg = {"role": role, "baseDir": base, "corePort": port, "trustedBaseOwner": DATA_OWNER}
        runner.check_data_tree(cfg)
        source = inventory(tx, runner, base, bins)
        runner.health(cfg, services, bins, source["binaries"])
        runner.core_scheduler_idle(cfg)
        print(json.dumps({"state": "legacy_layout_verified", "role": role,
                          "baseDir": str(base), "corePort": port,
                          "legacyVersion": legacy, "target": TARGET,
                          "source": source, "trustedBaseOwner": DATA_OWNER, "requiresSignedBundle": True,
                          "requiresCloneAcceptance": True}, indent=2))
        return
    if not a.work:
        raise ValueError("--work is required except for --doctor")
    work = protected(a.work, private=True)
    if not a.status:
        if not all((a.public_key, a.archive, a.manifest, a.sha256)):
            raise ValueError("archive, manifest, public key and SHA256 are required")
        key = protected(a.public_key, file=True)
        archive = protected(a.archive, file=True)
        manifest = protected(a.manifest, file=True)
        if hashlib.sha256(installer.public_key(key)).hexdigest() != TRUST:
            raise ValueError("release trust anchor mismatch")
        if not HEX.fullmatch(a.sha256):
            raise ValueError("expected independently obtained archive SHA256")
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
    if not arch:
        raise ValueError("unsupported architecture")
    # Private work directory is single-use. Interrupted runs are never replayed.
    lock = work / "migration.lock"
    with lock.open("a", encoding="ascii") as fd:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if a.status:
            print(json.dumps(existing_transaction(runner, work), indent=2))
            return
        if a.recover:
            recover(a, runner, tx, work, archive, manifest, key, arch)
            print(json.dumps(existing_transaction(runner, work), indent=2))
            return
        if any(p.name != lock.name for p in work.iterdir()):
            raise ValueError("work directory is not empty; inspect previous migration")
        absent_updater(runner)
        if os.path.lexists(HOST_MARKER):
            raise ValueError("previous legacy migration reserved this host; inspect its journal")
        base, port, version = discover(runner, a.base_dir, a.core_port)
        role, services, bins, mandatory = layout(runner, base, port)
        cfg = {"role": role, "baseDir": base, "corePort": port, "trustedBaseOwner": DATA_OWNER}
        runner.check_data_tree(cfg)
        source = inventory(tx, runner, base, bins)
        runner.health(cfg, services, bins, source["binaries"])
        universal, stage, staged = verified_stage(a, work, archive, manifest, key, arch)
        _, _, expected = tx.verify_staged_bundle(stage, arch, [p.name for p in bins])
        # Preflight updater configuration while old services still run.
        provision = provision_args(universal, cfg, key)
        run(*provision)
        runner.core_scheduler_idle(cfg)
        report = {"role": role, "baseDir": str(base), "corePort": port, "legacyVersion": version,
                  "target": TARGET, "revision": staged["revision"], "digest": a.sha256, "source": source,
                  "trustedBaseOwner": DATA_OWNER}
        runner.durable_json(work / "plan.json", report)
        if not a.apply:
            print(json.dumps(report, indent=2))
            return
        if not ((a.confirm_clone_tested or a.clone_rehearsal) and a.confirm_full_backup and a.confirm_writers_isolated and a.review):
            raise ValueError("apply requires reviewed clone, full restore point and writer isolation")
        review = json.loads(protected(a.review, file=True).read_text(encoding="utf-8"))
        require_review(review, report)
        # Atomically reserve the entire host, not merely this work directory.
        # Retain the marker even after interruption or rollback until reviewed.
        reserve_host(HOST_MARKER, work, runner.durable_json)
        absent_updater(runner)
        state = work / "migration.json"
        def record(phase):
            runner.durable_json(state, dict(report, state=phase, dataIdentity=cfg.get("_dataIdentity")))
        backup = work / "snapshot"
        stopped = touched = provisioning = False
        try:
            runner.check_data_tree(cfg)
            roots = configuration_roots(base, services, runner)
            record("stopping")
            stopped = True
            runner.stop_services(services)
            runner.core_scheduler_idle(cfg)
            require_review(source, inventory(tx, runner, base, bins))
            check = lambda: runner.maintenance_check(cfg, services)
            record("backing_up_configuration")
            config_backup = save_config_backup(work, roots)
            runner.durable_json(work / "configuration.json", {"sha256": tx.file_hash(config_backup), "roots": [str(p) for p in roots]})
            record("snapshotting")
            snap.snapshot(base, backup, check=check, binaries=bins, mandatory=mandatory)
            _, _, dbs, _ = tx.verify_snapshot_manifest(backup, mandatory)
            baseline = runner.snapshot_catalog(dbs)
            record("applying")
            touched = True
            tx.apply_upgrade(stage, backup, arch, check=check, binaries=bins, mandatory=mandatory)
            record("verifying")
            runner.check_data_tree(cfg)
            runner.start_services(services)
            hashes = {name: item["sha256"] for name, item in expected.items()}
            runner.health(cfg, services, bins, hashes)
            verify_live_paths(runner, cfg)
            runner.verify_live_catalog(cfg, baseline)
            # After provisioning begins, a partial timer/config write must
            # not be followed by an unsafe automatic database downgrade.
            record("provisioning")
            provisioning = True
            finish_provision(runner, cfg, services, bins, hashes, baseline, provision, key, archive, manifest)
            record("local_verified")
        except Exception:
            if provisioning:
                record("provisioning_incomplete_operator_required")
            elif stopped:
                try:
                    if touched:
                        record("rolling_back")
                        runner.stop_services(services)
                        tx.rollback_upgrade(backup, base, check=check, binaries=bins, mandatory=mandatory)
                        restore_configuration(work, runner, tx, check)
                    runner.check_data_tree(cfg)
                    runner.start_services(services)
                    runner.health(cfg, services, bins, source["binaries"])
                    verify_live_paths(runner, cfg)
                    if touched:
                        runner.verify_live_catalog(cfg, baseline, exact=True)
                    record("rolled_back" if touched else "rejected_services_restored")
                except Exception:
                    record("recovery_required" if touched else "pre_apply_restart_required")
            raise
        print(json.dumps({"state": "local_verified", "target": TARGET,
                          "remoteAcceptanceRequired": True, "work": str(work)}))

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--work", type=Path)
    for name in ("archive", "manifest", "public-key"):
        p.add_argument("--" + name, type=Path)
    p.add_argument("--sha256")
    p.add_argument("--base-dir", type=Path)
    p.add_argument("--core-port", type=int)
    p.add_argument("--trusted-base-owner", type=int, default=0, help="explicit numeric UID of root-equivalent InstallDir owner; never for untrusted users")
    action = p.add_mutually_exclusive_group()
    action.add_argument("--apply", action="store_true")
    action.add_argument("--recover", choices=("rollback", "provision", "restart"))
    action.add_argument("--status", action="store_true")
    action.add_argument("--doctor", action="store_true", help="inspect legacy host without staging or stopping services")
    p.add_argument("--confirm-rollback-data-loss", action="store_true")
    p.add_argument("--review", type=Path)
    mode = p.add_mutually_exclusive_group()
    mode.add_argument("--confirm-clone-tested", action="store_true")
    mode.add_argument("--clone-rehearsal", action="store_true", help="only for an isolated disposable clone")
    p.add_argument("--confirm-full-backup", action="store_true")
    p.add_argument("--confirm-writers-isolated", action="store_true")
    a = p.parse_args()
    try:
        migrate(a)
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as exc:
        raise SystemExit("Legacy migration refused: " + str(exc))

if __name__ == "__main__":
    main()
