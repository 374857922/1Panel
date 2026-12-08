#!/usr/bin/env python3
"""Independent, root-provisioned maintenance runner; no remote shell or package scripts."""
import argparse
import fcntl
import hashlib
import http.client
import importlib.util
import json
import os
import platform
import re
import socket
import shutil
import sqlite3
import stat
import subprocess
import sys
import tempfile
import time
import uuid
from contextlib import closing
from pathlib import Path

HERE = Path(__file__).resolve().parent
CONFIG = Path("/etc/1panel/fleet-updater.json")
UPDATER = "/usr/local/sbin/fleet-updater"
TAG = re.compile(r"v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})-fleet(?:-(dev|beta)\.([1-9][0-9]{0,5}))?$")
DIGEST = re.compile(r"[0-9a-f]{64}")
ID = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")
TERMINAL = {"confirmed", "rolled_back", "rejected", "unknown"}
ROLLING_BRIDGE = "v0.1.4-fleet-beta.4"

def path_is_relative_to(path, base):
    """Path.is_relative_to equivalent for vendor-maintained Python 3.7."""
    try:
        path.relative_to(base)
        return True
    except ValueError:
        return False


def load_helper(name):
    path = HERE / (name + ".py")
    secure(path, file=True)
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod

def secure(path, file=False, private=False):
    p = Path(path)
    if not p.is_absolute() or p.resolve(strict=True) != p:
        raise ValueError("unsafe local path")
    st = p.lstat()
    if st.st_uid != 0 or st.st_mode & 0o022:
        raise ValueError("path not root protected")
    if file and (not stat.S_ISREG(st.st_mode) or st.st_nlink != 1):
        raise ValueError("not a regular file")
    if not file and not stat.S_ISDIR(st.st_mode):
        raise ValueError("not a directory")
    if private and stat.S_IMODE(st.st_mode) != (0o600 if file else 0o700):
        raise ValueError("invalid private permissions")
    return p

def validate_data_path(base, path, owner=0, file=False):
    """Only the exact InstallDir may belong to an explicitly trusted admin UID.
    Other components must be root-owned and not group/world writable.
    This is not a sandbox against the trusted owner of InstallDir.
    """
    base, path = Path(base), Path(path)
    if type(owner) is not int or not 0 <= owner < 2**32-1:
        raise ValueError("invalid trusted base owner UID")
    if (not base.is_absolute() or base == Path("/") or ".." in base.parts
            or not path.is_absolute() or ".." in path.parts
            or (path != base and not path_is_relative_to(path, base / "1panel"))):
        raise ValueError("path outside permitted native data subtree")
    fd = os.open("/", os.O_PATH | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        current = Path("/")
        for idx, name in enumerate(path.parts[1:], 1):
            current /= name
            final = idx == len(path.parts)-1
            flags = os.O_PATH | os.O_NOFOLLOW
            if not (file and final):
                flags |= os.O_DIRECTORY
            child = os.open(name, flags, dir_fd=fd)
            os.close(fd)
            fd = child
            st = os.fstat(fd)
            expected = owner if current == base else 0
            if st.st_uid != expected or st.st_mode & 0o022:
                raise ValueError("unsafe data ownership or writable path: " + str(current)
                                 + " (actual UID " + str(st.st_uid) + ", expected " + str(expected) + ")")
            if file and final:
                if not stat.S_ISREG(st.st_mode) or st.st_nlink != 1:
                    raise ValueError("unsafe native data file: " + str(current))
            elif not stat.S_ISDIR(st.st_mode):
                raise ValueError("unsafe native data directory: " + str(current))
        st = os.fstat(fd)
        live = path.lstat()
        if (st.st_dev, st.st_ino) != (live.st_dev, live.st_ino) or path.resolve(strict=True) != path:
            raise ValueError("native data path changed: " + str(path))
        return st
    finally:
        os.close(fd)

def data_identity(cfg):
    base = cfg["baseDir"]
    owner = cfg.get("trustedBaseOwner", 0)
    return [[st.st_dev, st.st_ino] for st in
            (validate_data_path(base, path, owner) for path in
             (base, base / "1panel", base / "1panel" / "db"))]

def check_data_tree(cfg):
    if not cfg.get("trustedBaseOwner"):
        return
    identity = data_identity(cfg)
    previous = cfg.setdefault("_dataIdentity", identity)
    if previous != identity:
        raise ValueError("native data directory identity changed")
    base = cfg["baseDir"]
    for path in (base / "1panel" / "db").iterdir():
        validate_data_path(base, path, cfg["trustedBaseOwner"], file=True)
    if data_identity(cfg) != identity:
        raise ValueError("native data directory changed during validation")

def persist_data_identity(cfg, work):
    if cfg.get("trustedBaseOwner"):
        check_data_tree(cfg)
        durable_json(work/"data-identity.json", {"baseDir":str(cfg["baseDir"]),
                     "owner":cfg["trustedBaseOwner"],"identity":cfg["_dataIdentity"]})

def recover_data_identity(cfg, work):
    if cfg.get("trustedBaseOwner"):
        saved=read_json(work/"data-identity.json")
        if (saved.get("baseDir")!=str(cfg["baseDir"]) or saved.get("owner")!=cfg["trustedBaseOwner"]
                or saved.get("identity")!=data_identity(cfg)):
            raise ValueError("maintenance data directory identity changed since snapshot")
        cfg["_dataIdentity"]=saved["identity"]
        check_data_tree(cfg)

def require_updater_generation_idle(cfg):
    receipt=cfg["workDir"]/"updater-self-update.json"
    if os.path.lexists(receipt):
        state=read_json(receipt).get("state")
        if state not in {"confirmed","rolled_back"}:
            raise ValueError("interrupted updater self-update requires local recovery")

def maintenance_check(cfg, services):
    require_stopped(services)
    check_data_tree(cfg)

def read_json(path):
    p = secure(path, file=True, private=True)
    if p.stat().st_size > 65536:
        raise ValueError("record too large")
    return json.loads(p.read_text(encoding="utf-8"))

def durable_json(path, value):
    fd, tmp = tempfile.mkstemp(prefix=".updater-", dir=path.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as out:
            json.dump(value, out, separators=(",", ":"))
            out.write("\n")
            out.flush()
            os.fsync(out.fileno())
        os.replace(tmp, path)
        fd = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(fd)
        finally:
            os.close(fd)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)

def version_key(version):
    match = TAG.fullmatch(version)
    if not match:
        raise ValueError("invalid Fleet version")
    a,b,c,channel,n = match.groups()
    return int(a),int(b),int(c),{"dev":0,"beta":1,None:2}[channel],int(n or 0)

def check_upgrade_path(current, target, sources=None):
    if sources is not None:
        if (not isinstance(sources, list) or not 1 <= len(sources) <= 4
                or any(not isinstance(s, str) for s in sources) or len(set(sources)) != len(sources)
                or any(not version_key(ROLLING_BRIDGE) <= version_key(s) < version_key(target) for s in sources)
                or current not in sources):
            raise ValueError("unreviewed migration path")
        return
    allowed = (
        "v0.1.0-fleet-beta.2", "v0.1.0-fleet-beta.3", "v0.1.0-fleet-beta.4",
        "v0.1.1-fleet-beta.4", "v0.1.2-fleet-beta.4", "v0.1.3-fleet-beta.4", ROLLING_BRIDGE,
    )
    if (current, target) not in zip(allowed, allowed[1:]):
        raise ValueError("unreviewed migration path")

def settings():
    cfg = read_json(CONFIG)
    required = {"role","baseDir","cacheDir","jobDir","workDir","publicKeyFile","initialVersion","corePort"}
    if not required <= set(cfg) or set(cfg)-required-{"trustedBaseOwner"}:
        raise ValueError("unexpected updater settings")
    if cfg["role"] not in ("core","agent") or type(cfg["corePort"]) is not int or not 0 <= cfg["corePort"] <= 65535:
        raise ValueError("invalid updater role/port")
    if cfg["role"] == "core" and cfg["corePort"] == 0:
        raise ValueError("Core loopback port required")
    version_key(cfg["initialVersion"])
    for name in ("cacheDir","jobDir","workDir"):
        cfg[name] = secure(cfg[name], private=True)
    if len({cfg[n] for n in ("cacheDir","jobDir","workDir")}) != 3:
        raise ValueError("separate directories required")
    owner = cfg.get("trustedBaseOwner", 0)
    if type(owner) is not int or not 0 <= owner < 2**32-1:
        raise ValueError("invalid trusted base owner")
    if owner:
        cfg["baseDir"] = Path(cfg["baseDir"])
        check_data_tree(cfg)
    else:
        cfg["baseDir"] = secure(cfg["baseDir"])
    cfg["publicKeyFile"] = secure(cfg["publicKeyFile"], file=True)
    return cfg

def systemctl(*args):
    return subprocess.run(["/usr/bin/systemctl", *args], check=True, capture_output=True, text=True, timeout=90).stdout

def service_state(unit):
    result=subprocess.run(["/usr/bin/systemctl","show",unit,"--property=LoadState,ActiveState,MainPID","--no-pager"],capture_output=True,text=True,timeout=15)
    fields=dict(line.split("=",1) for line in result.stdout.splitlines() if "=" in line)
    if result.returncode and fields.get("LoadState")!="not-found":
        raise ValueError("service status unavailable")
    return fields

def components(role):
    services = ["1panel-agent.service","fleet-agent.service"]
    bins = [Path("/usr/local/bin/1panel-agent"),Path("/usr/local/sbin/fleet-agent")]
    mandatory = {"agent.db","task.db","alert.db"}
    if role == "core":
        services.insert(1,"1panel-core.service")
        bins.insert(1,Path("/usr/local/bin/1panel-core"))
        mandatory.add("core.db")
    return services,bins,mandatory

def require_stopped(services):
    for unit in services:
        state = service_state(unit)
        if state != {"LoadState":"loaded","ActiveState":"inactive","MainPID":"0"}:
            raise ValueError("writer not stopped: "+unit)

def stop_services(services):
    for unit in reversed(services):
        systemctl("stop",unit)
    require_stopped(services)

def start_services(services):
    for unit in services:
        systemctl("start",unit)

class UnixHTTP(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX,socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect("/etc/1panel/agent.sock")

def native_ready():
    conn = UnixHTTP("localhost",timeout=5)
    try:
        conn.request("POST","/api/v2/settings/search",body="{}",headers={"Content-Type":"application/json","X-Panel-User":"fleet-updater"})
        res = conn.getresponse()
        body = res.read(262145)
        if res.status != 200 or len(body)>262144:
            return False
        data = json.loads(body)
        return data.get("code")==200 and isinstance(data.get("data"),dict) and bool(data["data"].get("systemVersion"))
    finally:
        conn.close()

def health(cfg, services, bins, expected, seconds=90):
    # Confirm running executable identity, native API response and Core
    # loopback listener. Remote pinned mTLS health is additionally required
    # by the Core coordinator after a child update.
    deadline = time.monotonic()+seconds
    streak = 0
    while time.monotonic()<deadline:
        try:
            ready = True
            for unit, binary in zip(services,bins):
                state = service_state(unit)
                pid = int(state.get("MainPID","0"))
                if state.get("ActiveState")!="active" or pid<=0:
                    ready=False
                    break
                with open("/proc/%d/exe"%pid,"rb") as exe:
                    h=hashlib.sha256()
                    for block in iter(lambda:exe.read(1024*1024),b""):
                        h.update(block)
                    if h.hexdigest()!=expected[binary.name]:
                        ready=False
                        break
            if ready and native_ready():
                if cfg["role"]=="core":
                    with socket.create_connection(("127.0.0.1",cfg["corePort"]),timeout=3):
                        pass
                streak+=1
                if streak>=3:
                    return
            else:
                streak=0
        except (OSError, ValueError, subprocess.SubprocessError, http.client.HTTPException):
            streak=0
        time.sleep(2)
    raise RuntimeError("local readiness check failed")

def record(path, job, state, code=""):
    job.update(state=state,code=code,updatedAt=int(time.time()))
    durable_json(path,job)
    # Separate bounded timeline keeps beta.3's strict job schema compatible.
    # The job record is authoritative; a diagnostic write must never turn
    # an already-committed upgrade into a rollback.
    try:
        timeline=path.with_suffix(".events")
        events=read_json(timeline) if timeline.exists() else []
        if not isinstance(events,list) or len(events)>128:
            raise ValueError("invalid maintenance timeline")
        event={"state":state,"code":code,"at":job["updatedAt"]}
        if not events or events[-1]["state"]!=state or events[-1]["code"]!=code:
            durable_json(timeline,(events+[event])[-128:])
    except (OSError,ValueError,TypeError,KeyError):
        print("Fleet maintenance timeline write unavailable",file=sys.stderr)

def sqlite_catalog(path):
    secure(path,file=True)
    deadline=time.monotonic()+60
    with closing(sqlite3.connect(path.as_uri()+"?mode=ro",uri=True,timeout=5)) as conn:
        conn.execute("PRAGMA query_only=ON")
        conn.set_progress_handler(lambda: int(time.monotonic()>deadline),10000)
        if conn.execute("PRAGMA quick_check(1)").fetchall()!=[("ok",)]:
            raise ValueError("database integrity check failed")
        rows=conn.execute("SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type,name LIMIT 10001").fetchall()
        if len(rows)>10000: raise ValueError("database catalog too large")
        return {"tables":sorted(row[1] for row in rows if row[0]=="table"),
                "sha256":hashlib.sha256(json.dumps(rows,separators=(",",":"),ensure_ascii=True).encode()).hexdigest()}

def snapshot_catalog(dbs):
    return {name:sqlite_catalog(item["path"]) for name,item in dbs.items()}

def verify_live_catalog(cfg,baseline,exact=False):
    check_data_tree(cfg)
    dbdir=secure(cfg["baseDir"]/"1panel"/"db")
    actual={}
    for name,old in baseline.items():
        if not re.fullmatch(r"[A-Za-z0-9_.-]+\.db",name):
            raise ValueError("invalid baseline database name")
        new=sqlite_catalog(dbdir/name)
        if not set(old["tables"])<=set(new["tables"]):
            raise ValueError("migration removed an existing table; unreviewed schema change")
        if exact and new!=old:
            raise ValueError("rollback database schema differs from snapshot")
        actual[name]=new
    # Also inspect new databases rather than silently ignoring them.
    for path in dbdir.glob("*.db"):
        if path.name not in actual:
            if exact: raise ValueError("unexpected database after rollback")
            actual[path.name]=sqlite_catalog(path)
    check_data_tree(cfg)
    return actual

def core_scheduler_idle(cfg):
    check_data_tree(cfg)
    if cfg["role"]!="core":
        return
    db=cfg["baseDir"]/"1panel"/"db"/"core.db"
    secure(db,file=True)
    with closing(sqlite3.connect(db.as_uri()+"?mode=ro",uri=True,timeout=5)) as conn:
        tables={row[0] for row in conn.execute("SELECT name FROM sqlite_master WHERE type='table'")}
        if "fleet_scheduled_tasks" in tables and conn.execute("SELECT 1 FROM fleet_scheduled_tasks WHERE state IN ('queued','claimed','dispatching') OR (state='unknown' AND acknowledged=0) LIMIT 1").fetchone():
            raise ValueError("Core scheduler not drained")
        if "fleet_file_jobs" in tables and conn.execute("SELECT 1 FROM fleet_file_jobs WHERE state IN ('queued','running','unknown') LIMIT 1").fetchone():
            raise ValueError("Core file jobs not drained")

def run_one(cfg,path,job,snap,tx):
    services,bins,mandatory = components(cfg["role"])
    work = cfg["workDir"]/job["id"]
    stage = work/"stage"
    backup = work/"snapshot"
    ledger = cfg["workDir"]/"installed.json"
    stopped = False
    snapshot_ready = False
    touched = False
    commit_attempted = False
    try:
        if type(job.get("createdAt")) is not int or not 0 <= time.time()-job["createdAt"] <= 120:
            raise ValueError("maintenance request expired")
        if cfg["role"]=="agent" and os.path.lexists("/etc/1panel/fleet-agent/core-revoked"):
            raise ValueError("locally revoked pairing")
        record(path,job,"preparing")
        if cfg["role"]=="agent":
            core = service_state("1panel-core.service")
            if core.get("LoadState")!="not-found":
                raise ValueError("agent role refuses a machine with a Core service")
        elif service_state("fleet-agent.service").get("LoadState")=="not-found":
            services.remove("fleet-agent.service")
            bins.remove(Path("/usr/local/sbin/fleet-agent"))
        for unit in services:
            state=service_state(unit)
            if state.get("LoadState")!="loaded" or state.get("ActiveState")!="active":
                raise ValueError("maintenance requires running installed components")
        for b in bins:
            secure(b,file=True)
        installed = read_json(ledger)["version"] if ledger.exists() else cfg["initialVersion"]
        work.mkdir(mode=0o700)
        # Independent verification before stopping any services.
        out = subprocess.run([UPDATER,"-cache",str(cfg["cacheDir"]),"-pubkey-file",str(cfg["publicKeyFile"]),"-digest",job["digest"],"-stage",str(stage),"stage"],check=True,capture_output=True,text=True,timeout=300)
        target=json.loads(out.stdout)
        check_upgrade_path(installed, target["version"], target.get("upgradeFrom"))
        if job.get("version",target["version"])!=target["version"] or job.get("revision",target["revision"])!=target["revision"]:
            raise ValueError("queued job differs from signed release")
        arch={"x86_64":"amd64","aarch64":"arm64"}[platform.machine()]
        _,_,staged=tx.verify_staged_bundle(stage,arch,[b.name for b in bins])
        job["version"]=target["version"]
        job["revision"]=target["revision"]
        # All writes are explicitly maintenance-mode operations; never run
        # the uploaded archive's own scripts.
        check_data_tree(cfg)
        persist_data_identity(cfg,work)
        record(path,job,"stopping")
        stopped=True
        stop_services(services)
        core_scheduler_idle(cfg)
        record(path,job,"snapshotting")
        check=lambda: maintenance_check(cfg, services)
        snap.snapshot(cfg["baseDir"],backup,check=check,binaries=bins,mandatory=mandatory)
        _,_,snapshot_dbs,_=tx.verify_snapshot_manifest(backup,mandatory)
        baseline=snapshot_catalog(snapshot_dbs)
        snapshot_ready=True
        record(path,job,"applying")
        touched=True
        tx.apply_upgrade(stage,backup,arch,check=check,binaries=bins,mandatory=mandatory)
        record(path,job,"starting")
        check_data_tree(cfg)
        start_services(services)
        record(path,job,"verifying")
        health(cfg,services,bins,{name:item["sha256"] for name,item in staged.items()})
        actual=verify_live_catalog(cfg,baseline)
        durable_json(stage/"migration-check.json",{"before":baseline,"after":actual})
        # A failed fsync after rename can mean the new ledger is already
        # visible. Never cold-rollback once commit publication was attempted.
        commit_attempted=True
        durable_json(ledger,{"version":target["version"],"revision":target["revision"],"digest":job["digest"]})
        record(path,job,"confirmed","LOCAL_READINESS_VERIFIED")
    except Exception:
        # No raw exception paths/credentials in API-facing status. If the
        # snapshot cannot be restored safely, leave an explicit unknown job.
        if commit_attempted:
            record(path,job,"unknown","COMMIT_OR_RESULT_PUBLICATION_UNCERTAIN")
        elif touched and snapshot_ready:
            try:
                record(path,job,"rolling_back")
                stop_services(services)
                tx.rollback_upgrade(backup,cfg["baseDir"],check=lambda:maintenance_check(cfg, services),binaries=bins,mandatory=mandatory)
                _,_,_,old=tx.verify_snapshot_manifest(backup,mandatory)
                check_data_tree(cfg)
                start_services(services)
                health(cfg,services,bins,{name:item["sha256"] for name,item in old.items()})
                verify_live_catalog(cfg,baseline,exact=True)
                record(path,job,"rolled_back","NEW_RELEASE_FAILED_OLD_RESTORED")
            except Exception:
                record(path,job,"unknown","ROLLBACK_REQUIRES_OPERATOR")
        elif stopped:
            try:
                check_data_tree(cfg)
                start_services(services)
                record(path,job,"rejected","PRE_APPLY_FAILED_SERVICES_RESTARTED")
            except Exception:
                record(path,job,"unknown","PRE_APPLY_RESTART_UNCONFIRMED")
        else:
            record(path,job,"rejected","PREFLIGHT_FAILED")

def valid_job(job, path):
    return isinstance(job,dict) and ID.fullmatch(str(job.get("id",""))) and path.name==job["id"]+".json" and DIGEST.fullmatch(str(job.get("digest",""))) and isinstance(job.get("state"),str)

def submit_local(cfg,digest):
    if not DIGEST.fullmatch(digest):
        raise ValueError("invalid archive digest")
    # Root-only bootstrap admission. Verify the package using the same
    # independent binary before writing a job, even on a beta.2 panel.
    for path in cfg["jobDir"].glob("*.json"):
        old=read_json(path)
        if not valid_job(old,path) or old["state"] not in TERMINAL-{"unknown"}:
            raise ValueError("pending or uncertain maintenance exists")
    if len(list(cfg["jobDir"].glob("*.json")))>=128:
        raise ValueError("maintenance journal full")
    core_scheduler_idle(cfg)
    out=subprocess.run([UPDATER,"-cache",str(cfg["cacheDir"]),"-pubkey-file",str(cfg["publicKeyFile"]),"list"],check=True,capture_output=True,text=True,timeout=60)
    matches=[m for m in json.loads(out.stdout) if m["sha256"]==digest]
    if len(matches)!=1:
        raise ValueError("signed release not cached")
    m=matches[0]
    ledger=cfg["workDir"]/"installed.json"
    current=read_json(ledger)["version"] if ledger.exists() else cfg["initialVersion"]
    check_upgrade_path(current, m["version"], m.get("upgradeFrom"))
    now=int(time.time())
    job={"id":str(uuid.uuid4()),"digest":digest,"version":m["version"],"revision":m["revision"],"state":"queued","createdAt":now,"updatedAt":now}
    durable_json(cfg["jobDir"]/(job["id"]+".json"),job)
    print(json.dumps(job))

def recover_local(cfg,job_id,mode,allow_data_loss,tx):
    if not ID.fullmatch(job_id):
        raise ValueError("invalid maintenance ID")
    path=cfg["jobDir"]/(job_id+".json")
    job=read_json(path)
    if not valid_job(job,path) or job["state"] in (TERMINAL-{"unknown"})|{"queued"}:
        raise ValueError("only interrupted maintenance may be recovered")
    # Never recover an older transaction over another live transaction.
    for other_path in cfg["jobDir"].glob("*.json"):
        if other_path==path:
            continue
        other=read_json(other_path)
        if not valid_job(other,other_path) or other["state"] not in TERMINAL-{"unknown"}:
            raise ValueError("another unresolved maintenance job exists")
        if other["createdAt"]>=job["createdAt"]:
            raise ValueError("refusing recovery over a newer or simultaneous job")
    work=secure(cfg["workDir"]/job_id,private=True)
    recover_data_identity(cfg,work)
    ledger=cfg["workDir"]/"installed.json"
    installed=read_json(ledger) if ledger.exists() else {"version":cfg["initialVersion"]}
    target=job.get("version","")
    if not TAG.fullmatch(target):
        raise ValueError("missing target version")
    services,bins,mandatory=components(cfg["role"])
    if cfg["role"]=="agent":
        if service_state("1panel-core.service").get("LoadState")!="not-found":
            raise ValueError("agent role refuses Core service")
    elif service_state("fleet-agent.service").get("LoadState")=="not-found":
        services.remove("fleet-agent.service")
        bins.remove(Path("/usr/local/sbin/fleet-agent"))
    if mode=="verify":
        # A crash after ledger commit but before final status publication
        # must not restore an older database. Re-derive expected hashes
        # independently from the signed cache, never from a mutable stage.
        if installed.get("version")!=target or installed.get("digest")!=job["digest"] or installed.get("revision")!=job.get("revision"):
            raise ValueError("no matching committed release ledger")
        arch={"x86_64":"amd64","aarch64":"arm64"}[platform.machine()]
        with tempfile.TemporaryDirectory(prefix=".recover-",dir=work) as folder:
            stage=Path(folder)/"stage"
            out=subprocess.run([UPDATER,"-cache",str(cfg["cacheDir"]),"-pubkey-file",str(cfg["publicKeyFile"]),"-digest",job["digest"],"-stage",str(stage),"stage"],check=True,capture_output=True,text=True,timeout=300)
            verified=json.loads(out.stdout)
            if verified["version"]!=target or verified["revision"]!=job["revision"]:
                raise ValueError("cached release differs from committed job")
            _,_,expected=tx.verify_staged_bundle(stage,arch,[b.name for b in bins])
            health(cfg,services,bins,{name:item["sha256"] for name,item in expected.items()})
            backup=secure(work/"snapshot",private=True)
            _,_,dbs,_=tx.verify_snapshot_manifest(backup,mandatory)
            verify_live_catalog(cfg,snapshot_catalog(dbs))
        record(path,job,"confirmed","RECOVERED_COMMITTED_RELEASE")
        return
    if mode!="rollback" or not allow_data_loss:
        raise ValueError("explicit cold rollback data-loss confirmation required")
    if version_key(installed["version"])>=version_key(target):
        raise ValueError("committed or newer release cannot use interrupted rollback")
    backup=secure(work/"snapshot",private=True)
    _,_,dbs,old=tx.verify_snapshot_manifest(backup,mandatory)
    baseline=snapshot_catalog(dbs)
    if set(old)!={b.name for b in bins}:
        raise ValueError("snapshot role or binary set changed")
    # The operator must first preserve current data independently. Only a
    # verified snapshot from this UUID may be restored; no arbitrary path.
    # Repeated interruption during recovery remains unknown and can be
    # explicitly retried with the same snapshot after operator inspection.
    record(path,job,"rolling_back","OPERATOR_RECOVERY")
    try:
        check_data_tree(cfg)
        stop_services(services)
        tx.rollback_upgrade(backup,cfg["baseDir"],check=lambda:maintenance_check(cfg, services),binaries=bins,mandatory=mandatory)
        check_data_tree(cfg)
        start_services(services)
        health(cfg,services,bins,{name:item["sha256"] for name,item in old.items()})
        verify_live_catalog(cfg,baseline,exact=True)
        record(path,job,"rolled_back","RECOVERED_COLD_SNAPSHOT")
    except Exception:
        record(path,job,"unknown","RECOVERY_FAILED")
        raise

def history_tree_bytes(path):
    # No links, special files, filesystem crossings or unexpected top-level
    # content. Only the exact UUID directory created by this runner qualifies.
    secure(path,private=True)
    if path.is_mount() or not {p.name for p in path.iterdir()} <= {"stage","snapshot","data-identity.json"}:
        raise ValueError("unexpected maintenance work directory")
    device=path.stat().st_dev
    total=0
    for directory,dirs,files in os.walk(path,followlinks=False):
        for name in dirs+files:
            p=Path(directory)/name
            st=p.lstat()
            if st.st_uid!=os.geteuid() or st.st_dev!=device or st.st_mode&0o022:
                raise ValueError("unsafe history object")
            if stat.S_ISDIR(st.st_mode):
                if p.is_mount(): raise ValueError("mounted history directory")
            elif stat.S_ISREG(st.st_mode) and st.st_nlink==1:
                total+=st.st_size
            else:
                raise ValueError("history links/special files refused")
    return total

def prune_history(cfg,days,keep,apply,tx):
    if type(days) is not int or days<30 or days>3650 or type(keep) is not int or keep<3 or keep>128:
        raise ValueError("retention requires at least 30 days and three newest jobs")
    rows=[]
    for path in cfg["jobDir"].glob("*.json"):
        job=read_json(path)
        if not valid_job(job,path) or job["state"] not in TERMINAL-{"unknown"}:
            raise ValueError("maintenance history has unresolved jobs")
        if type(job.get("createdAt")) is not int or type(job.get("updatedAt")) is not int or not 0<job["createdAt"]<=job["updatedAt"]<=time.time():
            raise ValueError("invalid history timestamps")
        rows.append(job)
    if len(rows)>128: raise ValueError("too many job records")
    rows.sort(key=lambda j:(j["createdAt"],j["id"]),reverse=True)
    retained={j["id"] for j in rows[:keep]}
    for state in ("confirmed","rolled_back"):
        recent=next((j for j in rows if j["state"]==state),None)
        if recent: retained.add(recent["id"])
    work=cfg["workDir"]
    ledger=work/"installed.json"
    installed=read_json(ledger) if ledger.exists() else {}
    if installed and (not DIGEST.fullmatch(installed.get("digest","")) or not TAG.fullmatch(installed.get("version",""))):
        raise ValueError("invalid installed ledger")
    now=int(time.time())
    report={"dryRun":not apply,"candidates":[],"removed":[],"quarantined":[]}
    # An interrupted cleanup is never silently deleted or replayed.
    for path in work.glob(".prune-*"):
        report["quarantined"].append(path.name)
    if report["quarantined"] and apply: raise ValueError("inspect interrupted cleanup first")
    _,_,mandatory=components(cfg["role"])
    for j in rows:
        if j["id"] in retained or j["digest"]==installed.get("digest") or now-j["updatedAt"]<days*86400:
            continue
        path=work/j["id"]
        if not path.exists() and not path.is_symlink(): continue
        size=history_tree_bytes(path)
        if (path/"snapshot").exists():
            tx.verify_snapshot_manifest(path/"snapshot",mandatory)
        report["candidates"].append({"id":j["id"],"state":j["state"],"bytes":size})
    if apply:
        for candidate in report["candidates"]:
            ident=candidate["id"]
            path=work/ident
            # Preserve the independent journal and the installed ledger.
            # Rename to a distinct durable quarantine before unlinking.
            if history_tree_bytes(path)!=candidate["bytes"]: raise ValueError("history changed after plan")
            dest=work/(".prune-"+ident)
            if dest.exists() or dest.is_symlink(): raise ValueError("cleanup destination exists")
            os.rename(path,dest)
            fd=os.open(work,os.O_RDONLY|os.O_DIRECTORY)
            try: os.fsync(fd)
            finally: os.close(fd)
            shutil.rmtree(dest)
            fd=os.open(work,os.O_RDONLY|os.O_DIRECTORY)
            try: os.fsync(fd)
            finally: os.close(fd)
            report["removed"].append(ident)
    return report

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--submit",help="root-only bootstrap: enqueue an already verified cached digest")
    parser.add_argument("--recover",help="root-only interrupted maintenance UUID")
    parser.add_argument("--prune-history",action="store_true",help="dry-run terminal maintenance snapshot/stage retention")
    parser.add_argument("--apply-prune",action="store_true")
    parser.add_argument("--retention-days",type=int,default=30)
    parser.add_argument("--keep-jobs",type=int,default=3)
    parser.add_argument("--recover-mode",choices=["verify","rollback"],default="verify")
    parser.add_argument("--confirm-rollback-data-loss",action="store_true")
    parser.add_argument("--confirm-maintenance",action="store_true")
    args=parser.parse_args()
    if sum(bool(x) for x in (args.submit,args.recover,args.prune_history))>1:
        parser.error("submit, recover and prune are mutually exclusive")
    if args.apply_prune and not args.prune_history:
        parser.error("apply-prune requires prune-history")
    if (args.submit or args.recover or args.apply_prune) and not args.confirm_maintenance:
        parser.error("explicit maintenance confirmation required")
    if os.geteuid()!=0:
        raise ValueError("root runner required")
    secure(HERE)
    cfg=settings()
    secure(Path(UPDATER),file=True)
    snap=load_helper("native-upgrade-snapshot")
    tx=load_helper("native-upgrade-transaction")
    fd=os.open(cfg["jobDir"],os.O_RDONLY|os.O_DIRECTORY)
    try:
        try:
            fcntl.flock(fd,fcntl.LOCK_EX|fcntl.LOCK_NB)
        except BlockingIOError:
            if args.submit or args.recover or args.prune_history:
                raise ValueError("updater busy")
            return
        require_updater_generation_idle(cfg)
        if args.submit:
            submit_local(cfg,args.submit)
            return
        if args.recover:
            recover_local(cfg,args.recover,args.recover_mode,args.confirm_rollback_data_loss,tx)
            return
        if args.prune_history:
            print(json.dumps(prune_history(cfg,args.retention_days,args.keep_jobs,args.apply_prune,tx)))
            return
        jobs=[]
        for path in sorted(cfg["jobDir"].glob("*.json")):
            job=read_json(path)
            if not valid_job(job,path):
                raise ValueError("invalid job record")
            if job["state"]=="unknown":
                return
            if job["state"] not in TERMINAL|{"queued"}:
                # A crash may have left services stopped or partially migrated.
                # Never replay an interrupted upgrade or overwrite its snapshot.
                record(path,job,"unknown","INTERRUPTED_MAINTENANCE_REQUIRES_OPERATOR")
                return
            if job["state"]=="queued":
                jobs.append((path,job))
        if jobs:
            path,job=jobs[0]
            run_one(cfg,path,job,snap,tx)
    finally:
        os.close(fd)

if __name__=="__main__":
    try:
        main()
    except Exception as exc:
        print("Fleet updater refused or failed:",type(exc).__name__,file=sys.stderr)
        sys.exit(1)
