#!/usr/bin/env python3
"""Root-only updater generation replacement, with a durable rollback receipt.

Run this script and its verifier from an independently trusted release stage,
not from arbitrary uploaded files. Stop and disable fleet-updater.timer first.
No panel databases, keys, systemd units or configuration are modified.
"""
import argparse
import fcntl
import hashlib
import json
import os
import platform
import re
import stat
import subprocess
import tempfile
import uuid
from pathlib import Path

CONFIG=Path("/etc/1panel/fleet-updater.json")
FILES={
    "fleet-updater":Path("/usr/local/sbin/fleet-updater"),
    "fleet-updater-runner.py":Path("/usr/local/lib/1panel-fleet/fleet-updater-runner.py"),
    "native-upgrade-snapshot.py":Path("/usr/local/lib/1panel-fleet/native-upgrade-snapshot.py"),
    "native-upgrade-transaction.py":Path("/usr/local/lib/1panel-fleet/native-upgrade-transaction.py"),
}
TAG=re.compile(r"v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})-fleet(?:-(dev|beta)\.([1-9][0-9]{0,5}))?$")
DIGEST=re.compile(r"[0-9a-f]{64}")

def version(v):
    m=TAG.fullmatch(v)
    if not m: raise ValueError("invalid updater version")
    a,b,c,ch,n=m.groups()
    return int(a),int(b),int(c),{"dev":0,"beta":1,None:2}[ch],int(n or 0)

def protected(p,directory=False,private=False):
    if not p.is_absolute() or p.resolve(strict=True)!=p: raise ValueError("unsafe path")
    for parent in p.parents:
        st=parent.lstat()
        if st.st_uid!=0 or st.st_mode&0o022: raise ValueError("unsafe parent")
    st=p.lstat()
    if st.st_uid!=0 or st.st_mode&0o022: raise ValueError("unsafe owner/mode")
    if directory:
        if not stat.S_ISDIR(st.st_mode): raise ValueError("expected directory")
    elif not stat.S_ISREG(st.st_mode) or st.st_nlink!=1:
        raise ValueError("expected regular file")
    if private and stat.S_IMODE(st.st_mode)!=(0o700 if directory else 0o600): raise ValueError("expected private permissions")
    return st

def load(p):
    protected(p,private=True)
    if p.stat().st_size>65536: raise ValueError("oversized receipt")
    return json.loads(p.read_text())

def digest(p):
    h=hashlib.sha256()
    with p.open("rb") as f:
        for b in iter(lambda:f.read(1024*1024),b""): h.update(b)
    return h.hexdigest()

def syncdir(p):
    fd=os.open(p,os.O_RDONLY|os.O_DIRECTORY)
    try: os.fsync(fd)
    finally: os.close(fd)

def publish(p,raw,mode):
    protected(p.parent,directory=True)
    fd,tmp=tempfile.mkstemp(prefix=".updater-replace-",dir=p.parent)
    try:
        with os.fdopen(fd,"wb") as f:
            os.fchmod(f.fileno(),mode)
            f.write(raw);f.flush();os.fsync(f.fileno())
        os.replace(tmp,p);syncdir(p.parent)
    finally:
        if os.path.exists(tmp): os.unlink(tmp)

def record(path,journal,state):
    journal["state"]=state
    publish(path,(json.dumps(journal,separators=(",",":"))+"\n").encode(),0o600)

def system_state():
    # Require persistent timer disablement so power loss cannot launch a
    # partially replaced generation. A manually started service also shares
    # the job-directory flock and cannot execute a queued upgrade here.
    for unit in ("fleet-updater.timer","fleet-updater.service"):
        p=subprocess.run(["/usr/bin/systemctl","show",unit,"--property=LoadState,ActiveState,UnitFileState"],capture_output=True,text=True,check=True,timeout=15)
        fields=dict(line.split("=",1) for line in p.stdout.splitlines() if "=" in line)
        if fields.get("LoadState")!="loaded" or fields.get("ActiveState")!="inactive":
            raise ValueError("stop updater service and timer first")
        if unit.endswith(".timer") and fields.get("UnitFileState")!="disabled":
            raise ValueError("disable updater timer persistently first")

def ensure_idle(jobs):
    for path in jobs.glob("*.json"):
        j=load(path)
        if j.get("state") not in {"confirmed","rolled_back","rejected"}:
            raise ValueError("pending or unknown panel upgrade")

def verify_stage(stage):
    protected(stage,directory=True,private=True)
    sums={}
    for line in (stage/"SHA256SUMS").read_text().splitlines():
        h,sep,name=line.partition("  ")
        if not sep or name not in FILES or name in sums or not DIGEST.fullmatch(h): raise ValueError("invalid updater stage")
        sums[name]=h
    if set(sums)!=set(FILES): raise ValueError("missing updater component")
    for name,h in sums.items():
        p=stage/name;protected(p,private=True)
        if digest(p)!=h: raise ValueError("stage checksum mismatch")
        if name.endswith(".py"):
            compile(p.read_bytes(),name,"exec")
    return sums

def restore(receipt,j,work):
    if not re.fullmatch("[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}",j["id"]): raise ValueError("invalid receipt ID")
    backup=work/("self-update-"+j["id"])
    protected(backup,directory=True,private=True)
    if set(j["old"])!=set(FILES) or set(j["new"])!=set(FILES): raise ValueError("incomplete receipt")
    for name,dest in FILES.items():
        protected(dest);protected(backup/name,private=True)
        if digest(backup/name)!=j["old"][name]["sha256"] or digest(dest) not in {j["old"][name]["sha256"],j["new"][name]}:
            raise ValueError("backup corruption or live generation drift")
        if j["old"][name]["mode"] not in (0o644,0o755): raise ValueError("invalid old mode")
    record(receipt,j,"rolling_back")
    for name,dest in FILES.items():
        publish(dest,(backup/name).read_bytes(),j["old"][name]["mode"])
        if digest(dest)!=j["old"][name]["sha256"]: raise ValueError("rollback checksum mismatch")
    record(receipt,j,"rolled_back")

def apply(cfg,work,receipt,verifier,release,current):
    if not DIGEST.fullmatch(release): raise ValueError("invalid release digest")
    if receipt.exists():
        previous=load(receipt)
        if previous["state"] not in {"confirmed","rolled_back"}: raise ValueError("recover previous self-update first")
        known=previous["target"] if previous["state"]=="confirmed" else previous["previous"]
        if current!=known: raise ValueError("updater baseline differs from receipt")
    version(current)
    protected(verifier)
    # The externally trusted verifier must not be one of the binaries being
    # replaced. It validates the archive and the independently installed key.
    if verifier in FILES.values(): raise ValueError("use independent trusted verifier")
    with tempfile.TemporaryDirectory(prefix=".self-stage-",dir=work) as folder:
        stage=Path(folder)/"stage"
        out=subprocess.run([str(verifier),"-cache",cfg["cacheDir"],"-pubkey-file",cfg["publicKeyFile"],"-digest",release,"-stage",str(stage),"stage-updater"],check=True,capture_output=True,text=True,timeout=300)
        meta=json.loads(out.stdout)
        if meta["state"]!="verified_updater_staged" or version(meta["version"])<=version(current): raise ValueError("non-increasing updater version")
        new=verify_stage(stage)
        ident=str(uuid.uuid4())
        backup=work/("self-update-"+ident);backup.mkdir(mode=0o700)
        old={}
        for name,dest in FILES.items():
            st=protected(dest);mode=stat.S_IMODE(st.st_mode)
            if mode not in (0o644,0o755): raise ValueError("unexpected installed mode")
            publish(backup/name,dest.read_bytes(),0o600)
            old[name]={"sha256":digest(backup/name),"mode":mode}
            if digest(dest)!=old[name]["sha256"]: raise ValueError("installed generation changed during snapshot")
        syncdir(work)
        j={"id":ident,"previous":current,"target":meta["version"],"digest":release,"old":old,"new":new}
        record(receipt,j,"prepared")
        try:
            record(receipt,j,"applying")
            for name,dest in FILES.items():
                if digest(dest)!=old[name]["sha256"]: raise ValueError("live generation changed")
                publish(dest,(stage/name).read_bytes(),0o755 if name=="fleet-updater" else 0o644)
                if digest(dest)!=new[name]: raise ValueError("installed checksum mismatch")
            # Test the installed verifier against the current release cache.
            result=subprocess.run([str(FILES["fleet-updater"]),"-cache",cfg["cacheDir"],"-pubkey-file",cfg["publicKeyFile"],"list"],check=True,capture_output=True,text=True,timeout=60)
            if not any(m["sha256"]==release for m in json.loads(result.stdout)): raise ValueError("new updater cache self-check failed")
            record(receipt,j,"confirmed")
        except Exception:
            try: restore(receipt,j,work)
            except Exception: record(receipt,j,"unknown")
            raise

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--verifier",type=Path)
    p.add_argument("--digest")
    p.add_argument("--current-updater-version")
    p.add_argument("--rollback",action="store_true")
    p.add_argument("--confirm",action="store_true")
    a=p.parse_args()
    if os.geteuid()!=0 or not a.confirm: p.error("root and explicit confirmation required")
    if not a.rollback and not (a.verifier and a.digest and a.current_updater_version): p.error("trusted verifier, digest and real updater baseline required")
    cfg=load(CONFIG)
    work=Path(cfg["workDir"]);jobs=Path(cfg["jobDir"])
    protected(work,directory=True,private=True);protected(jobs,directory=True,private=True)
    receipt=work/"updater-self-update.json"
    system_state()
    fd=os.open(jobs,os.O_RDONLY|os.O_DIRECTORY)
    try:
        fcntl.flock(fd,fcntl.LOCK_EX|fcntl.LOCK_NB)
        ensure_idle(jobs)
        if a.rollback:
            j=load(receipt)
            if j["state"] not in {"prepared","applying","unknown","rolling_back","confirmed"}: raise ValueError("no recoverable updater generation")
            ledger=work/"installed.json"
            installed=load(ledger)["version"] if ledger.exists() else cfg["initialVersion"]
            if version(installed)>version(j["previous"]):
                raise ValueError("installed panel may require newer updater; refusing rollback")
            restore(receipt,j,work)
        else:
            apply(cfg,work,receipt,a.verifier,a.digest,a.current_updater_version)
        print(json.dumps(load(receipt)))
    finally: os.close(fd)
    # Intentionally never re-enable timer automatically. Operator must review
    # receipt and explicitly re-enable after a successful upgrade or rollback.

if __name__=="__main__":
    try: main()
    except Exception as exc: raise SystemExit("Updater self-maintenance refused/failed: "+type(exc).__name__)
