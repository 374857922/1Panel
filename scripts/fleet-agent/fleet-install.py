#!/usr/bin/env python3
"""Install Fleet Core from a signed offline bundle, or plan a legacy migration."""
import argparse
import base64
import hashlib
import importlib
import importlib.util
import ipaddress
import json
import os
import platform
import re
import shutil
import socket
import ssl
import stat
import subprocess
import sys
import tempfile
import time
import zipfile
from pathlib import Path

verify = importlib.import_module("verify-offline")
STATE = Path("/var/lib/1panel-fleet-install")
CACHE = Path("/var/lib/1panel-fleet-releases")
CONTROL = Path("/usr/local/bin/1pctl")
UPDATER = Path("/etc/1panel/fleet-updater.json")
UNITS = ("1panel-core.service", "1panel-agent.service", "fleet-agent.service", "fleet-updater.timer")
KEY_SHA256 = "e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391"

BRIDGE_SOURCE = "v0.1.3-fleet-beta.4"
BRIDGE_TARGET = "v0.1.4-fleet-beta.4"

def run(*args, capture=False, timeout=300):
    return subprocess.run(args, check=True, text=True, stdout=subprocess.PIPE if capture else None,
                          timeout=timeout).stdout


def exists(path):
    return os.path.lexists(path)


def protected_dir(path, private=False):
    for directory in (path, *path.parents):
        info = directory.lstat()
        if not stat.S_ISDIR(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
            raise ValueError(f"目录必须由 root 保护且不能是链接：{directory}")
    if private and stat.S_IMODE(path.stat().st_mode) != 0o700:
        raise ValueError(f"目录权限必须为 0700：{path}")


def write_state(intent):
    with tempfile.NamedTemporaryFile(mode="w", dir=STATE, delete=False, encoding="ascii") as tmp:
        name = tmp.name
        try:
            json.dump(intent, tmp)
            tmp.write("\n")
            tmp.flush()
            os.fsync(tmp.fileno())
            os.replace(name, STATE / "install.json")
            fd = os.open(STATE, os.O_DIRECTORY)
            try:
                os.fsync(fd)
            finally:
                os.close(fd)
        finally:
            if exists(name):
                os.unlink(name)


def assert_empty_host(base):
    for path in (CONTROL, Path("/etc/1panel"), Path("/usr/local/bin/1panel-core"),
                 Path("/usr/local/bin/1panel-agent"), Path("/usr/local/sbin/fleet-agent"),
                 Path("/usr/local/lib/1panel-fleet"), Path("/var/lib/1panel-fleet-legacy-migration"),
                 CACHE, base / "1panel", Path("/opt/1panel")):
        if exists(path):
            return False
    blank = True
    for unit in UNITS:
        result = subprocess.run(("systemctl", "show", "-p", "LoadState", "--value", unit),
                                capture_output=True, text=True, timeout=15)
        if result.stdout.strip() != "not-found":
            if result.returncode or not result.stdout.strip():
                raise ValueError(f"无法确认 systemd 服务状态：{unit}")
            blank = False
        if exists(Path("/etc/systemd/system") / (unit + ".d")):
            blank = False
    return blank


def bounded(path, size):
    with path.open("rb") as stream:
        content = stream.read(size + 1)
    if len(content) > size:
        raise ValueError(f"输入文件超出大小限制：{path}")
    return content


def authenticate(manifest, key, explicit_key, scratch, arch, verifier):
    raw = bounded(key, 128)
    public_key = raw if len(raw) == 32 else base64.b64decode(raw.strip(), validate=True)
    if len(public_key) != 32 or (not explicit_key and hashlib.sha256(public_key).hexdigest() != KEY_SHA256):
        raise ValueError("发行公钥与受信任的公钥不匹配")
    if verifier is None:
        verifier = scratch / f"fleet-updater-linux-{arch}"
        with zipfile.ZipFile(sys.argv[0]) as bootstrap:
            with bootstrap.open(verifier.name) as source, verifier.open("xb") as dest:
                shutil.copyfileobj(source, dest)
        verifier.chmod(0o700)
    key_file = scratch / "fleet-release.pub"
    key_file.write_bytes(public_key)
    result = run(verifier.absolute(), "-pubkey-file", key_file, "-manifest", manifest, "verify-manifest", capture=True)
    return json.loads(result), key_file

def read_embedded_release(scratch, a):
    try:
        with zipfile.ZipFile(sys.argv[0]) as bootstrap:
            for name, limit in (("fleet-release.json", 64 * 1024), ("fleet-release.pub", 128)):
                item = bootstrap.getinfo("release/" + name)
                if item.file_size > limit:
                    raise ValueError("内置发行清单或公钥超出大小限制")
                (scratch / name).write_bytes(bootstrap.read(item))
    except (KeyError, zipfile.BadZipFile):
        raise ValueError("该入口未内置发行包，请通过 --bundle 指定通用离线包") from None
    a.manifest = a.manifest or scratch / "fleet-release.json"
    return a.public_key or scratch / "fleet-release.pub"


def unpack_embedded_archive(scratch, release):
    with zipfile.ZipFile(sys.argv[0]) as bootstrap:
        item = bootstrap.getinfo("release/" + release["archive"])
        if item.file_size != release["size"]:
            raise ValueError("内置离线包大小与签名清单不一致")
        destination = scratch / release["archive"]
        with bootstrap.open(item) as source, destination.open("xb") as dest:
            shutil.copyfileobj(source, dest)
    return destination



def cached_import(stage, arch, cache, key, manifest, archive, expected):
    cache.mkdir(mode=0o700, exist_ok=True)
    protected_dir(cache, private=True)
    result = run(stage / f"fleet-updater-linux-{arch}", "-cache", cache, "-pubkey-file", key,
                 "-manifest", manifest, "-archive", archive, "import", capture=True)
    imported = json.loads(result)
    if any(imported.get(field) != expected[field] for field in ("sha256", "version", "revision")):
        raise ValueError("暂存和导入使用的签名发行不一致")
    return cache / expected["sha256"]


def bridge_upgrade(a, release, stage, arch):
    if release["version"] != BRIDGE_TARGET:
        raise ValueError(f"过渡入口只接受 {BRIDGE_TARGET} 签名发行包")
    verifier = stage / f"fleet-updater-linux-{arch}"
    identity = json.loads(run(verifier, "version", capture=True))
    if any(identity.get(name) != release[name] for name in ("version", "revision")) or identity.get("arch") != arch:
        raise ValueError("过渡工具的构建身份与签名清单不一致")
    spec = importlib.util.spec_from_file_location("fleet_bridge", stage / "fleet-updater-runner.py")
    runner = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(runner)
    cfg = runner.settings()
    runner.require_updater_generation_idle(cfg)
    ledger = cfg["workDir"] / "installed.json"
    current = runner.read_json(ledger)["version"] if exists(ledger) else cfg["initialVersion"]
    if current == BRIDGE_TARGET:
        print("此主机已完成版本过渡，请从发布中心检查后续更新。")
        return
    if current != BRIDGE_SOURCE:
        raise ValueError(f"本机已安装版本为 {current}，此入口要求 {BRIDGE_SOURCE}")
    receipt = cfg["workDir"] / "updater-self-update.json"
    generation = BRIDGE_SOURCE
    if exists(receipt):
        saved = runner.read_json(receipt)
        generation = saved["target"] if saved["state"] == "confirmed" else saved["previous"]
        if generation not in {BRIDGE_SOURCE, BRIDGE_TARGET} or (generation == BRIDGE_TARGET and saved.get("digest") != release["sha256"]):
            raise ValueError("本机 Updater 回执与过渡发行不匹配")

    options = ("-cache", cfg["cacheDir"], "-pubkey-file", cfg["publicKeyFile"])
    # Recheck the candidate against the provisioned host key. The key supplied
    # to extract the installer must never replace the host's release trust.
    trusted = json.loads(run(verifier, "-pubkey-file", cfg["publicKeyFile"], "-manifest", a.manifest, "verify-manifest", capture=True))
    if trusted != release:
        raise ValueError("过渡发行与本机信任锚核对结果不同")
    info = json.loads(run(verifier, *options, "list", capture=True))
    matches = [item for item in info if item["version"] == generation]
    if len(matches) != 1:
        raise ValueError("请先在本机导入当前 Updater 版本对应的签名包")
    current_stage = stage.parent / "previous-updater"
    run(verifier, *options, "-digest", matches[0]["sha256"], "-stage", current_stage, "stage-updater", capture=True)
    installed = Path(runner.UPDATER)
    for name in (installed.name, "fleet-updater-runner.py", "native-upgrade-snapshot.py", "native-upgrade-transaction.py"):
        path = installed if name == installed.name else Path("/usr/local/lib/1panel-fleet") / name
        if verify.file_hash(runner.secure(path, file=True)) != verify.file_hash(current_stage / name):
            raise ValueError(f"已安装 Updater 的组成文件与签名包不一致：{name}")

    runner.core_scheduler_idle(cfg)
    if any(runner.read_json(p)["state"] not in {"confirmed", "rolled_back", "rejected"} for p in cfg["jobDir"].glob("*.json")):
        raise ValueError("先处理未完成或结果不确定的升级任务")
    print(json.dumps({"role": cfg["role"], "from": current, "to": BRIDGE_TARGET, "updater": generation}), flush=True)
    if a.plan:
        return
    if input("确认备份可恢复、任务已排空并已隔离写入，输入 UPGRADE ").strip() != "UPGRADE":
        return

    cached_import(stage, arch, cfg["cacheDir"], cfg["publicKeyFile"], a.manifest, a.bundle, release)
    if generation != BRIDGE_TARGET:
        if runner.service_state("fleet-updater.service").get("ActiveState") != "inactive":
            raise ValueError("Updater 服务正在运行，请等待其完成")
        run("systemctl", "disable", "--now", "fleet-updater.timer")
        run(sys.executable, stage / "upgrade-updater.py", "--verifier", verifier, "--digest", release["sha256"],
            "--current-updater-version", generation, "--confirm", capture=True)
        saved = runner.read_json(receipt)
        if saved.get("state") != "confirmed" or saved.get("target") != BRIDGE_TARGET or saved.get("digest") != release["sha256"]:
            raise ValueError("Updater 过渡未确认，检查本机回执后再开启定时器")
    run("systemctl", "enable", "--now", "fleet-updater.timer")
    run(sys.executable, "/usr/local/lib/1panel-fleet/fleet-updater-runner.py", "--submit", release["sha256"], "--confirm-maintenance")
    print("本机升级已入队，执行结果见 fleet-updater.service 日志或发布中心。")


def choose_port(port):
    if port and not 1 <= port <= 65535:
        raise ValueError("端口须在 1 到 65535 之间")
    with socket.socket(socket.AF_INET) as probe:
        probe.bind(("0.0.0.0", port))
        return probe.getsockname()[1]


def panel_host(host):
    if not host:
        try:
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as route:
                route.connect(("192.0.2.1", 9))  # Select a local address without sending a packet.
                host = route.getsockname()[0]
        except OSError:
            host = socket.gethostname()
    try:
        address = ipaddress.ip_address(host)
    except ValueError:
        if not re.fullmatch(r"[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?", host):
            raise ValueError("--host 须为面板 IP 地址或 DNS 名称") from None
        return host
    if address.version != 4:
        raise ValueError("主控初装使用 IPv4 监听，请输入 IPv4 地址或 DNS 名称")
    return str(address)


def install_certificate(base, host):
    data = base / "1panel"
    data.mkdir(exist_ok=True)
    protected_dir(data)
    secret = data / "secret"
    secret.mkdir(mode=0o700, exist_ok=True)
    protected_dir(secret)
    cert, key = secret / "server.crt", secret / "server.key"
    if not exists(cert) or not exists(key):
        # Generate the pair as one private unit. On retry complete publication
        # from that same pair before starting Core.
        pair = STATE / "tls"
        if not exists(pair):
            with tempfile.TemporaryDirectory(dir=STATE) as pending:
                dest = Path(pending) / "tls"
                dest.mkdir(mode=0o700)
                try:
                    ipaddress.ip_address(host)
                    primary = "IP:" + host
                except ValueError:
                    primary = "DNS:" + host
                run("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
                    "-nodes", "-days", "365", "-subj", "/CN=" + host,
                    "-addext", "subjectAltName=" + primary + ",DNS:localhost,IP:127.0.0.1,IP:::1",
                    "-out", dest / cert.name, "-keyout", dest / key.name)
                os.rename(dest, pair)
        protected_dir(pair, private=True)
        for path in (cert, key):
            source = pair / path.name
            if exists(path):
                if path.is_symlink() or not path.is_file() or path.read_bytes() != source.read_bytes():
                    raise ValueError(f"检测到面板证书文件变化：{path}")
                continue
            with tempfile.NamedTemporaryFile(dir=secret) as tmp:
                tmp.write(source.read_bytes())
                tmp.flush()
                os.fsync(tmp.fileno())
                os.link(tmp.name, path)
    for path in (cert, key):
        info = path.lstat()
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
            raise ValueError(f"面板证书文件不安全：{path}")
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    tls.load_cert_chain(cert, key)
    return cert


def ready(port, cert):
    tls = ssl.create_default_context(cafile=str(cert))
    for _ in range(30):
        try:
            if stat.S_ISSOCK(Path("/etc/1panel/agent.sock").stat().st_mode):
                with socket.create_connection(("127.0.0.1", port), timeout=2) as connection:
                    with tls.wrap_socket(connection, server_hostname="127.0.0.1"):
                        return
        except OSError:
            pass
        time.sleep(1)
    raise ValueError("面板 HTTPS 或原生 Agent socket 未就绪，请检查 1panel-core 和 1panel-agent 服务日志")


def install(a, release, key, stage, arch, previous):
    base = Path(previous["baseDir"]) if previous else (a.base_dir or Path("/opt"))
    protected_dir(base)
    if previous:
        if previous["phase"] == "complete":
            print("主控已完成安装。查看当前入口：sudo 1pctl user-info")
            return
        if (any(previous[name] != release[name] for name in ("sha256", "revision", "version"))
                or previous["keySHA256"] != verify.file_hash(key)):
            raise ValueError("检测到未完成安装，请使用上次验签通过的同一发行包和公钥重试")
        if ((a.port and a.port != previous["port"]) or (a.host and panel_host(a.host) != previous["host"])
                or (a.base_dir and a.base_dir != base)):
            raise ValueError("恢复须沿用原安装目录、端口和主机名")
    elif not assert_empty_host(base):
        raise ValueError("主控安装期间检测到已有 1Panel 或 Fleet 文件")
    if not (stage / "fleet-install.py").is_file():
        raise ValueError("该发行包不包含一键主控安装支持")
    offline = getattr(a, "offline", False)
    if previous and offline != previous.get("offline", False):
        raise ValueError("恢复须沿用原离线模式")
    intent = previous or {"offline": offline, "phase": "native", "baseDir": str(base), "port": choose_port(a.port),
                          "host": panel_host(a.host), "sha256": release["sha256"],
                          "revision": release["revision"], "version": release["version"], "keySHA256": verify.file_hash(key)}
    print(json.dumps({**intent, "role": "core", "arch": arch}, ensure_ascii=False), flush=True)
    if a.plan:
        return
    identity = json.loads(run(stage / f"fleet-updater-linux-{arch}", "version", capture=True))
    if any(identity.get(name) != release[name] for name in ("version", "revision")) or identity.get("arch") != arch:
        raise ValueError("安装组件的发行版本或构建提交与签名清单不一致")
    if not previous:
        if not a.yes and input("安装 Fleet 主控？[y/N] ").lower().strip() not in {"y", "yes"}:
            return
        STATE.mkdir(mode=0o700, exist_ok=True)
        protected_dir(STATE, private=True)
        write_state(intent)
    if intent["phase"] == "native":
        cert = install_certificate(base, intent["host"])
        flags = ("--offline",) if offline else ()
        run("sh", stage / "install-standalone.sh", "--role", "core", "--fresh-managed",
            "--base-dir", base, "--port", str(intent["port"]), *flags)
        ready(intent["port"], cert)
        intent["phase"] = "updater"
        write_state(intent)
    cert = base / "1panel" / "secret" / "server.crt"
    # A retry after a lost restart first restores service availability so the
    # provisioning helper can verify the live native layout.
    run("systemctl", "start", "1panel-agent.service", "1panel-core.service")
    ready(intent["port"], cert)
    cached_import(stage, arch, CACHE, key, a.manifest, a.bundle, release)
    run(sys.executable, stage / "install-updater.py", "--stage", stage, "--role", "core",
        "--base-dir", base, "--core-port", str(intent["port"]), "--current-version", release["version"],
        "--public-key", key, "--offline", "--confirm-trusted-stage", "--defer-timer", "--apply")
    run("systemctl", "restart", "1panel-core.service")
    ready(intent["port"], cert)
    run("systemctl", "enable", "--now", "fleet-updater.timer")
    run("systemctl", "is-active", "--quiet", "fleet-updater.timer")
    intent["phase"] = "complete"
    write_state(intent)
    print(f"主控已就绪：https://{intent['host']}:{intent['port']}。获取完整入口和初始凭据：sudo 1pctl user-info")
    print("面板 TLS 证书 SHA-256：" + hashlib.sha256(ssl.PEM_cert_to_DER_cert(cert.read_text())).hexdigest())


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--bundle", type=Path, help="使用单独提供的通用离线包")
    parser.add_argument("--manifest", type=Path, help="默认使用包旁的 fleet-release.json")
    parser.add_argument("--public-key", type=Path, help="管理员通过独立信任渠道取得的公钥")
    parser.add_argument("--verifier", type=Path, help="直接运行源码时使用通过可信渠道构建的 fleet-updater")
    parser.add_argument("--base-dir", type=Path, help="新装默认使用 /opt")
    parser.add_argument("--port", type=int, default=0, help="默认选择可用端口")
    parser.add_argument("--host", help="浏览器访问的 IPv4 地址或 DNS 名称，默认自动识别")
    parser.add_argument("--offline", action="store_true", help="首次启动前持久化纯离线模式")
    parser.add_argument("--fresh-only", action="store_true", help="拒绝既有安装的迁移或覆盖")
    parser.add_argument("--yes", action="store_true", help="确认空白主控安装")
    parser.add_argument("--plan", action="store_true", help="仅验证和显示计划")
    parser.add_argument("--bridge-upgrade", action="store_true", help="将已部署的 v0.1.3 Fleet Core 或子节点过渡到 v0.1.4")
    parser.add_argument("--migrate", nargs=argparse.REMAINDER, help="传给旧版迁移工具的选项，须放到最后")
    a = parser.parse_args()
    if platform.system() != "Linux" or os.geteuid() != 0 or not Path("/run/systemd/system").is_dir():
        parser.error("请在 systemd Linux 主机以 sudo 运行")
    if a.base_dir and (not re.fullmatch(r"/[A-Za-z0-9_./-]+", str(a.base_dir)) or ".." in a.base_dir.parts):
        parser.error("--base-dir 须为绝对路径，且只能使用字母、数字、下划线、点、斜线和连字符")
    if (a.offline or a.fresh_only) and (a.migrate is not None or a.bridge_upgrade):
        parser.error("离线新装与迁移/过渡升级入口分开")
    if a.plan and a.migrate is not None:
        parser.error("--plan 与 --migrate 分开运行")
    if a.bridge_upgrade and (a.migrate is not None or a.yes):
        parser.error("过渡升级独立运行，执行时需要交互确认")
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
    if not arch:
        parser.error("仅支持 amd64 和 arm64")
    if a.bundle:
        a.bundle = a.bundle.absolute()
        a.manifest = a.manifest or a.bundle.with_name("fleet-release.json")
    explicit_key = a.public_key is not None
    os.umask(0o077)
    protected_dir(STATE.parent)
    import fcntl

    # Lock a permanent parent descriptor even on preflight. This keeps a second
    # invocation from mistaking an in-progress fresh install for a legacy host.
    fd = os.open(STATE.parent, os.O_DIRECTORY)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        intent_path = STATE / "install.json"
        previous = None
        if exists(STATE):
            protected_dir(STATE, private=True)
            if exists(intent_path):
                previous = json.loads(bounded(intent_path, 4096))
                if previous.get("phase") not in {"native", "updater", "complete"}:
                    raise ValueError("无法识别已有安装记录，请通过本机检查 " + str(intent_path))
        if previous and previous["phase"] == "complete" and a.migrate is None and not a.bridge_upgrade:
            print("主控已完成安装。查看当前入口：sudo 1pctl user-info")
            return
        legacy = not previous and not assert_empty_host(a.base_dir or Path("/opt"))
        if legacy and (a.fresh_only or a.offline):
            raise ValueError("离线新装拒绝已有面板；请使用独立升级入口")
        with tempfile.TemporaryDirectory(prefix=".fleet-install-", dir=STATE.parent) as tmp:
            tmp = Path(tmp)
            public_key = (a.public_key or a.bundle.with_name("fleet-release.pub")) if a.bundle else read_embedded_release(tmp, a)
            release, key = authenticate(a.manifest, public_key, explicit_key, tmp, arch, a.verifier)
            if not a.bundle:
                a.bundle = unpack_embedded_archive(tmp, release)
            stage = tmp / "verified"
            staged = verify.verify_and_stage(a.bundle, release["sha256"], stage, arch)
            if staged["revision"] != release["revision"]:
                raise ValueError("签名清单与包内构建版本不一致")
            if a.bridge_upgrade:
                bridge_upgrade(a, release, stage, arch)
                return
            if a.migrate is not None and not legacy:
                raise ValueError("仅支持从既有旧版 1Panel 安装执行冷迁移")
            if legacy:
                if exists(UPDATER) and a.migrate is None:
                    print("检测到已配置独立 Updater 的 1Panel，请使用面板发布中心进行升级。")
                    return
                args = a.migrate or ["--doctor"]
                reserved = {"--archive", "--manifest", "--public-key", "--sha256"}
                if any(x.split("=", 1)[0] in reserved for x in args):
                    raise ValueError("迁移使用一键入口已验签的发行包")
                if "--doctor" in args or "--status" in args:
                    run(sys.executable, stage / "migrate-legacy.py", *args)
                else:
                    cached = cached_import(stage, arch, tmp / "cache", key, a.manifest, a.bundle, release)
                    run(sys.executable, stage / "migrate-legacy.py", *args, "--archive", cached / release["archive"],
                        "--manifest", cached / "fleet-release.json", "--public-key", key, "--sha256", release["sha256"],
                        timeout=3600)
                return
            install(a, release, key, stage, arch, previous)
    finally:
        os.close(fd)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, TypeError, EOFError, subprocess.SubprocessError, zipfile.BadZipFile) as exc:
        raise SystemExit(f"Fleet 安装未完成：{exc}") from None
