#!/usr/bin/env python3
"""Explicit local provisioning from an independently verified universal bundle."""
import argparse
import base64
import hashlib
import importlib.util
import json
import os
import platform
import re
import stat
import subprocess
import tempfile
from pathlib import Path

TAG = re.compile(r"v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})-fleet(?:-(beta|dev)\.([1-9][0-9]{0,5}))?$")
STATE = Path("/var/lib")
LIB = Path("/usr/local/lib/1panel-fleet")
CONFIG = Path("/etc/1panel/fleet-updater.json")
SYSTEMD = Path("/etc/systemd/system")

def checked(path, directory=False):
    if not path.is_absolute() or path.resolve(strict=True)!=path:
        raise ValueError("unsafe path: "+str(path))
    st=path.lstat()
    if st.st_uid!=0 or st.st_mode & 0o022:
        raise ValueError("not root protected: "+str(path))
    if directory:
        if not stat.S_ISDIR(st.st_mode): raise ValueError("not directory")
    elif not stat.S_ISREG(st.st_mode) or st.st_nlink!=1:
        raise ValueError("not regular file")
    return st

def public_key(path):
    raw=path.read_bytes()
    if len(raw)==32: return raw
    key=base64.b64decode(raw.strip(),validate=True)
    if len(key)!=32: raise ValueError("Ed25519 public key must be 32 bytes")
    return key

def show(unit):
    p=subprocess.run(["/usr/bin/systemctl","show",unit,"--property=LoadState,ActiveState,MainPID"],capture_output=True,text=True,timeout=15)
    fields=dict(line.split("=",1) for line in p.stdout.splitlines() if "=" in line)
    if p.returncode and fields.get("LoadState")!="not-found": raise ValueError("service status failed")
    return fields

def service(unit, binary):
    f=show(unit)
    if f.get("LoadState")!="loaded" or f.get("ActiveState")!="active" or int(f.get("MainPID","0"))<=0:
        raise ValueError("required installed service is not active: "+unit)
    checked(Path(binary))
    if os.readlink("/proc/"+f["MainPID"]+"/exe")!=binary:
        raise ValueError("service executable differs from supported layout: "+unit)

def file_hash(path):
    h=hashlib.sha256()
    with path.open("rb") as f:
        for b in iter(lambda:f.read(1024*1024),b""): h.update(b)
    return h.hexdigest()

def ensure_dir(path, mode, apply):
    if path.exists() or path.is_symlink():
        st=checked(path,True)
        if mode==0o700 and stat.S_IMODE(st.st_mode)!=mode:
            raise ValueError("directory must be 0700: "+str(path))
    elif apply:
        checked(path.parent,True)
        path.mkdir(mode=mode)
        os.chmod(path,mode)

def put(path,data,mode,apply,created=None):
    if path.exists() or path.is_symlink():
        st=checked(path)
        if stat.S_IMODE(st.st_mode)!=mode or path.read_bytes()!=data:
            raise ValueError("existing file differs; review manually: "+str(path))
        return
    if not apply: return
    checked(path.parent,True)
    fd,tmp=tempfile.mkstemp(prefix=".fleet-provision-",dir=path.parent)
    try:
        with os.fdopen(fd,"wb") as out:
            os.fchmod(out.fileno(),mode)
            out.write(data)
            out.flush()
            os.fsync(out.fileno())
        os.link(tmp,path)  # no replacement, including a raced destination
        if created is not None: created.append((path, hashlib.sha256(data).hexdigest(), mode))
        d=os.open(path.parent,os.O_RDONLY|os.O_DIRECTORY)
        try: os.fsync(d)
        finally: os.close(d)
    finally: os.unlink(tmp)

def compensate_created(created):
    """Remove only files published by this invocation, still byte/mode identical.
    Keep directories and release cache; never recursively remove state.
    """
    for path, digest, mode in reversed(created):
        if not os.path.lexists(path):
            continue
        st = checked(path)
        if stat.S_IMODE(st.st_mode) != mode or file_hash(path) != digest:
            raise ValueError("provisioned file changed; operator review required: " + str(path))
        path.unlink()
        fd = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY)
        try: os.fsync(fd)
        finally: os.close(fd)

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--stage",type=Path,required=True,help="root-owned verified universal archive stage")
    p.add_argument("--role",choices=["core","agent"],required=True)
    p.add_argument("--base-dir",type=Path,required=True,help="existing 1Panel InstallDir, e.g. /opt")
    p.add_argument("--current-version",required=True,help="actual installed Fleet baseline tag")
    p.add_argument("--public-key",type=Path,required=True,help="independently trusted raw/base64 Ed25519 public key")
    p.add_argument("--core-port",type=int,default=0)
    p.add_argument("--trusted-base-owner",type=int,default=0,help="explicit root-equivalent administrator UID for InstallDir only")
    p.add_argument("--offline",action="store_true")
    p.add_argument("--apply",action="store_true")
    p.add_argument("--defer-timer",action="store_true",help="publish files without enabling the timer; legacy bridge activates it after validation")
    p.add_argument("--confirm-trusted-stage",action="store_true")
    a=p.parse_args()
    if os.geteuid()!=0 or not a.confirm_trusted_stage:
        p.error("root and confirmation of independently verified stage required")
    if not TAG.fullmatch(a.current_version) or not 0<=a.core_port<=65535 or (a.role=="core")!=(a.core_port>0):
        p.error("valid baseline and correct role/port required")
    arch={"x86_64":"amd64","aarch64":"arm64"}.get(platform.machine())
    if not arch: p.error("unsupported machine")
    checked(a.stage,True)
    checked(a.stage/"SHA256SUMS")
    if not 0 <= a.trusted_base_owner < 2**32-1:
        raise ValueError("invalid trusted base owner UID")
    db=a.base_dir/"1panel"/"db"
    if a.trusted_base_owner:
        helper=Path(__file__).resolve().with_name("fleet-updater-runner.py")
        checked(helper)
        spec=importlib.util.spec_from_file_location("data_policy",helper)
        policy=importlib.util.module_from_spec(spec)
        spec.loader.exec_module(policy)
        policy.check_data_tree({"baseDir":a.base_dir,"trustedBaseOwner":a.trusted_base_owner})
    else:
        checked(a.base_dir,True)
        checked(db,True)
    mandatory={"agent.db","task.db","alert.db"}
    if a.role=="core": mandatory.add("core.db")
    for name in mandatory: checked(db/name)
    service("1panel-agent.service","/usr/local/bin/1panel-agent")
    if a.role=="core":
        service("1panel-core.service","/usr/local/bin/1panel-core")
        if show("fleet-agent.service").get("LoadState")!="not-found": service("fleet-agent.service","/usr/local/sbin/fleet-agent")
    else:
        if show("1panel-core.service").get("LoadState")!="not-found": raise ValueError("child role refuses Core service")
        service("fleet-agent.service","/usr/local/sbin/fleet-agent")
        checked(Path("/etc/1panel/fleet-agent"),True)
    key=public_key(a.public_key)
    encoded=base64.b64encode(key).decode("ascii")
    cache=STATE/"1panel-fleet-releases"
    jobs=STATE/"1panel-fleet-upgrade-jobs"
    work=STATE/"1panel-fleet-upgrade-work"
    keyfile=Path("/etc/1panel/fleet-release.pub") if a.role=="core" else Path("/etc/1panel/fleet-agent/update.pub")
    config={"role":a.role,"baseDir":str(a.base_dir),"cacheDir":str(cache),"jobDir":str(jobs),"workDir":str(work),"publicKeyFile":str(keyfile),"initialVersion":a.current_version,"corePort":a.core_port}
    if a.trusted_base_owner: config["trustedBaseOwner"]=a.trusted_base_owner
    configbytes=(json.dumps(config,separators=(",",":"))+"\n").encode()
    files={}
    sums={}
    for line in (a.stage/"SHA256SUMS").read_text(encoding="ascii").splitlines():
        digest,sep,name=line.partition("  ")
        if not sep or name in sums or not re.fullmatch("[0-9a-f]{64}",digest): raise ValueError("invalid stage manifest")
        sums[name]=digest
    def source(name):
        path=a.stage/name
        checked(path)
        if file_hash(path)!=sums.get(name): raise ValueError("stage checksum mismatch: "+name)
        return path.read_bytes()
    files[Path("/usr/local/sbin/fleet-updater")]=(source("fleet-updater-linux-"+arch),0o755)
    for name in ("fleet-updater-runner.py","native-upgrade-snapshot.py","native-upgrade-transaction.py"):
        files[LIB/name]=(source(name),0o644)
    for name in ("fleet-updater.service","fleet-updater.timer"):
        files[SYSTEMD/name]=(source(name),0o644)
    if keyfile.exists() or keyfile.is_symlink():
        checked(keyfile)
        if public_key(keyfile)!=key: raise ValueError("existing release key differs; do not rotate implicitly")
    else:
        files[keyfile]=((encoded+"\n").encode(),0o600)
    files[CONFIG]=(configbytes,0o600)
    if a.role=="core":
        unit="1panel-core.service.d"
        dropin="[Service]\nEnvironment=PANEL_FLEET_MONITOR=true\nEnvironment=PANEL_FLEET_TASK_SCHEDULER=true\nEnvironment=PANEL_FLEET_UPDATER_ENABLED=true\nEnvironment=PANEL_FLEET_RELEASE_DIR="+str(cache)+"\nEnvironment=PANEL_FLEET_UPDATE_PUBKEY="+encoded+"\n"
        if a.offline: dropin+="Environment=PANEL_FLEET_RELEASE_OFFLINE=true\n"
    else:
        unit="fleet-agent.service.d"
        dropin="[Service]\nStateDirectory=1panel-fleet-releases\nStateDirectoryMode=0700\nEnvironment=PANEL_FLEET_AGENT_RELEASE_DIR="+str(cache)+"\nEnvironment=PANEL_FLEET_UPDATER_ENABLED=true\nReadWritePaths="+str(jobs)+"\n"
    files[SYSTEMD/unit/"90-fleet-updater.conf"]=(dropin.encode(),0o644)
    dirs=[(cache,0o700),(jobs,0o700),(work,0o700),(LIB,0o755),(SYSTEMD/unit,0o755)]
    # Validate conflicts before publishing anything. Never replace a local
    # admin's configuration, helpers, updater binary or key silently.
    for path,mode in dirs: ensure_dir(path,mode,False)
    for path,(data,mode) in files.items(): put(path,data,mode,False)
    if a.apply:
        os.umask(0o077)
        for path,mode in dirs: ensure_dir(path,mode,True)
        created=[]
        try:
            for path,(data,mode) in files.items(): put(path,data,mode,True,created)
            subprocess.run(["/usr/bin/systemctl","daemon-reload"],check=True,timeout=60)
        except (OSError, ValueError, subprocess.SubprocessError):
            if a.defer_timer:
                compensate_created(created)
                subprocess.run(["/usr/bin/systemctl","daemon-reload"],check=True,timeout=60)
            raise
        if not a.defer_timer:
            subprocess.run(["/usr/bin/systemctl","enable","--now","fleet-updater.timer"],check=True,timeout=60)
    print(json.dumps({"role":a.role,"architecture":arch,"baseline":a.current_version,"configured":a.apply,"runningPanelRestarted":False,"cache":str(cache),"jobDirectory":str(jobs),"publicKeySHA256":hashlib.sha256(key).hexdigest()}))

if __name__=="__main__":
    try: main()
    except (OSError,ValueError,subprocess.SubprocessError) as exc:
        raise SystemExit("Updater provisioning refused: "+str(exc))
