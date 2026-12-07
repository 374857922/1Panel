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
from pathlib import Path

HERE = Path(__file__).resolve().parent
TARGET = "v0.1.1-fleet-beta.4"
TRUST = "e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391"
HEX = re.compile(r"[0-9a-f]{64}")
PY = "/usr/bin/python3"
HOST_MARKER = Path("/var/lib/1panel-fleet-legacy-migration")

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

def run(*args, timeout=900):
    # stderr is intentionally retained for the local administrator.
    return subprocess.run([str(x) for x in args], check=True, text=True,
                          stdout=subprocess.PIPE, timeout=timeout).stdout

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
    dbdir = protected(base / "1panel" / "db")
    if role == "agent" and os.path.lexists(dbdir / "core.db"):
        raise ValueError("agent contains Core database")
    for name in mandatory:
        protected(dbdir / name, file=True)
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
            "schemas": {p.name: runner.sqlite_catalog(protected(p, file=True))
                        for p in sorted(dbdir.glob("*.db"))}}

def require_review(review, actual):
    if review != actual:
        raise ValueError("legacy binary/schema fingerprint differs from reviewed clone")

def provision_args(universal, cfg, key):
    args = [PY, universal / "install-updater.py", "--stage", universal,
            "--role", cfg["role"], "--base-dir", cfg["baseDir"],
            "--current-version", TARGET, "--public-key", key,
            "--confirm-trusted-stage"]
    if cfg["role"] == "core":
        args += ["--core-port", str(cfg["corePort"]), "--offline"]
    return args

def migrate(a):
    if os.geteuid() != 0:
        raise ValueError("root required")
    os.umask(0o077)
    protected(HERE)
    for name in ("fleet-updater-runner", "native-upgrade-snapshot",
                 "native-upgrade-transaction", "verify-offline", "install-updater"):
        protected(HERE / (name + ".py"), file=True)
    runner = load(HERE, "fleet-updater-runner")
    snap = load(HERE, "native-upgrade-snapshot")
    tx = load(HERE, "native-upgrade-transaction")
    installer = load(HERE, "install-updater")
    base = protected(a.base_dir)
    work = protected(a.work, private=True)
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
        if any(p.name != lock.name for p in work.iterdir()):
            raise ValueError("work directory is not empty; inspect previous migration")
        absent_updater(runner)
        if os.path.lexists(HOST_MARKER):
            raise ValueError("previous legacy migration reserved this host; inspect its journal")
        role, services, bins, mandatory = layout(runner, base, a.core_port)
        cfg = {"role": role, "baseDir": base, "corePort": a.core_port}
        source = inventory(tx, runner, base, bins)
        runner.health(cfg, services, bins, source["binaries"])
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
        _, _, expected = tx.verify_staged_bundle(stage, arch, [p.name for p in bins])
        # Preflight updater configuration while old services still run.
        provision = provision_args(universal, cfg, key)
        run(*provision)
        runner.core_scheduler_idle(cfg)
        report = {"role": role, "baseDir": str(base), "corePort": a.core_port,
                  "target": TARGET, "revision": staged["revision"], "digest": a.sha256, "source": source}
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
            runner.durable_json(state, dict(report, state=phase))
        backup = work / "snapshot"
        stopped = touched = provisioning = False
        try:
            record("stopping")
            stopped = True
            runner.stop_services(services)
            runner.core_scheduler_idle(cfg)
            require_review(source, inventory(tx, runner, base, bins))
            check = lambda: runner.require_stopped(services)
            record("snapshotting")
            snap.snapshot(base, backup, check=check, binaries=bins, mandatory=mandatory)
            _, _, dbs, _ = tx.verify_snapshot_manifest(backup, mandatory)
            baseline = runner.snapshot_catalog(dbs)
            record("applying")
            touched = True
            tx.apply_upgrade(stage, backup, arch, check=check, binaries=bins, mandatory=mandatory)
            record("verifying")
            runner.start_services(services)
            hashes = {name: item["sha256"] for name, item in expected.items()}
            runner.health(cfg, services, bins, hashes)
            runner.verify_live_catalog(cfg, baseline)
            # After provisioning begins, a partial timer/config write must
            # not be followed by an unsafe automatic database downgrade.
            record("provisioning")
            provisioning = True
            run(*provision, "--apply")
            runner.stop_services(services)
            runner.start_services(services)
            runner.health(cfg, services, bins, hashes)
            runner.verify_live_catalog(cfg, baseline)
            # Populate the official release cache without submitting a job.
            pub = (Path("/etc/1panel/fleet-release.pub") if role == "core"
                   else Path("/etc/1panel/fleet-agent/update.pub"))
            run(runner.UPDATER, "-cache", "/var/lib/1panel-fleet-releases",
                "-pubkey-file", pub, "-manifest", manifest, "-archive", archive, "import")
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
                    runner.start_services(services)
                    runner.health(cfg, services, bins, source["binaries"])
                    if touched:
                        runner.verify_live_catalog(cfg, baseline, exact=True)
                    record("rolled_back" if touched else "rejected_services_restored")
                except Exception:
                    record("recovery_required")
            raise
        print(json.dumps({"state": "local_verified", "target": TARGET,
                          "remoteAcceptanceRequired": True, "work": str(work)}))

def main():
    p = argparse.ArgumentParser(description=__doc__)
    for name in ("base-dir", "work", "archive", "manifest", "public-key"):
        p.add_argument("--" + name, type=Path, required=True)
    p.add_argument("--sha256", required=True)
    p.add_argument("--core-port", type=int, default=0)
    p.add_argument("--apply", action="store_true")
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
