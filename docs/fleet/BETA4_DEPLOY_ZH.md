# 1Panel Fleet beta.4 中文部署与迁移手册

适用版本：**v0.1.0-fleet-beta.4**，Linux AMD64 / ARM64 通用签名包。发布提交：fb3675b7b0865b0fca248d1184d90796ee28b88c。

> 新部署优先选择 [v0.1.1-fleet-beta.4 修复版](BETA4_FIX1_RELEASE_ZH.md)，该版本已修复子节点 Core unit 遗留问题。本文固定下载地址、摘要及版本参数仍专用于原始 v0.1.0-fleet-beta.4，不得混用。

本手册同时覆盖全新 Core、全新子节点、beta.1 之前旧集群人工冷迁移、beta.2/3 升级、纯内网部署和故障恢复。命令依据该发布提交中的脚本编写；CI 已通过，但本手册未在实际混合集群上逐条执行。beta.4 是预发布版本，生产环境应先在可恢复的虚拟机克隆中验收。

## 1. 选择安装路径

| 当前环境 | 操作 |
| --- | --- |
| 全新 Linux 主控 | 第 2、3、4、6、8 节 |
| 全新 Linux 子节点 | 第 2、3、5、6、8 节 |
| beta.1 之前的已有 Fleet 集群 | 第 2、3、7、6、8 节；先克隆演练 |
| beta.2 | [BETA3_INSTALL.md](BETA3_INSTALL.md) → beta.3 → [BETA4_RELEASE.md](BETA4_RELEASE.md) |
| beta.3 | [BETA4_RELEASE.md](BETA4_RELEASE.md)，先更换独立 Updater，再升级组件 |
| 已安装 beta.4 | 不重复安装；按第 8、9 节管理 |
| 普通原版 1Panel、非标准服务路径、未知数据库版本 | 先核实兼容性，不直接覆盖 |

**不要对旧机器运行全新安装命令。** 现有 install-standalone.sh 虽然提供已有安装分支，但会修改原生版本字段并替换二进制，不具备完整冷迁移事务保护。自动 Updater 只允许 beta.2 → beta.3、beta.3 → beta.4，不支持 beta.1 之前直接在线跳级。第 7 节是人工冷迁移候选方案，不代表这种跨版本升级已经通过实机验收。

## 2. 系统准备

推荐独立 Linux systemd 主机，root 权限，Python 3.9+，具备 GNU 常用工具、openssl，联网下载时需要 curl。确认安装目录、端口、磁盘空间及防火墙。ARM64 与 AMD64 可混合纳管。Docker、Compose、系统依赖、镜像与应用商店数据不包含在通用包中；纯内网应提前准备可信的软件包、本地软件仓库和容器镜像，不依赖目标服务器访问外网。

```bash
uname -m
python3 --version
df -h /root /opt /var/lib
systemctl show 1panel-core.service 1panel-agent.service fleet-agent.service \
  -p LoadState -p ActiveState -p MainPID -p FragmentPath
ss -lntp
```

以下例子采用 /opt 作为实际 InstallDir，面板端口 18080，Agent 私网端口 9443。已有机器务必使用真实路径及端口；不要以示例值覆盖配置。所有后续命令均以 root 运行。每个代码块成功后再执行下一块，任何失败都要先排查，不能继续执行后续写入操作。

网络要求：

- 管理电脑访问 Core 的 HTTPS 面板端口；先限制管理来源 IP，再开启面板。
- Core 能访问 Agent 的内网、VPN 或 ZeroTier 私网地址与配对端口；只允许 Core 来源 IP 访问，不向公网开放 Agent。
- Native Agent 的 /etc/1panel/agent.sock 为本地 Unix socket，不映射到公网。
- 全新安装先初始化 Core，再注册 Agent。旧集群迁移前备份现有 CA、节点私钥、配对与数据库，禁止重新生成已存在的身份。

## 3. 下载并验证签名包（每台主机共用）

[正式发布页](https://github.com/374857922/1Panel/releases/tag/v0.1.0-fleet-beta.4)

下载通用 tar.gz、对应 .sha256 和 fleet-release.json，另从固定发布提交获取 verify-offline.py。以下使用 GitHub Release 资产元数据公布的 SHA256；如从镜像下载，仍与独立可信发布记录核对。发布公钥应由管理员从可信渠道确认；已有可信公钥不同则停止，不得自动更换。

```bash
umask 077
install -d -m 700 /root/fleet-beta4
cd /root/fleet-beta4
REV=fb3675b7b0865b0fca248d1184d90796ee28b88c
ARCHIVE="1panel-fleet-linux-all-$REV.tar.gz"
URL=https://github.com/374857922/1Panel/releases/download/v0.1.0-fleet-beta.4
SHA=f788de28eaaaa1ff0b23259e60fa5fca34d2d6ea519e726794ddc5aaa43e7054
case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64) ARCH=arm64 ;;
  *) echo "Unsupported architecture"; exit 1 ;;
esac

curl -fL --retry 3 -o "$ARCHIVE" "$URL/$ARCHIVE"
curl -fL --retry 3 -o "$ARCHIVE.sha256" "$URL/$ARCHIVE.sha256"
curl -fL --retry 3 -o fleet-release.json "$URL/fleet-release.json"
curl -fL --retry 3 -o verify-offline.py \
  "https://raw.githubusercontent.com/374857922/1Panel/$REV/scripts/fleet-agent/verify-offline.py"

printf '%s  %s\n' "$SHA" "$ARCHIVE" | sha256sum -c -
```

纯内网：在可信联网管理机下载四个文件，经受控介质拷贝到目标机 /root/fleet-beta4，跳过 curl 步骤，重新执行变量定义、架构判断及哈希校验。注意发布的 .sha256 文件可能包含构建时的 dist/ 路径；使用上述固定可信摘要验证本地文件，而不是为了通过检查任意修改摘要。

本项目 beta.3/4 共用的公开 Ed25519 公钥如下；应先与管理员持有的信任锚核实，绝不能部署私钥：

```bash
# 仅在确认公钥来源后写入新的迁移目录
printf '%s\n' '5rOl3UWgFDuPrNgI3rv/iqKvrIY3pOXEcmbbmNFjt6w=' > fleet-release.pub
base64 -d fleet-release.pub | sha256sum
# 预期：e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391
```

在可信 SHA256 核验通过后，用固定提交中的 verifier 安全解包，再用已核对的包内 Updater 进行签名验证。不要直接执行未验证压缩包内的脚本。

```bash
python3 verify-offline.py "$ARCHIVE" --sha256 "$SHA" --arch "$ARCH" \
  --stage /root/fleet-beta4/universal
install -d -m 700 /root/fleet-beta4/cache

./universal/fleet-updater-linux-"$ARCH" \
  -cache /root/fleet-beta4/cache \
  -pubkey-file /root/fleet-beta4/fleet-release.pub \
  -manifest /root/fleet-beta4/fleet-release.json \
  -archive "/root/fleet-beta4/$ARCHIVE" import

./universal/fleet-updater-linux-"$ARCH" \
  -cache /root/fleet-beta4/cache \
  -pubkey-file /root/fleet-beta4/fleet-release.pub \
  -digest "$SHA" -stage /root/fleet-beta4/native stage

(cd native && sha256sum -c SHA256SUMS)
```

import 必须成功，返回版本必须是 v0.1.0-fleet-beta.4、revision 必须与 REV 一致。universal 是完整通用包（含安装脚本）；native 是匹配本机架构的组件暂存目录。重复执行时不要覆盖已有暂存或备份；先核对原有内容或使用新的私有目录。上述命令仅准备文件，不安装组件。

## 4. 全新部署 Core 主控

只在确认没有既有 1Panel、Fleet 数据和 unit 的空白服务器执行。先记录初始系统状态，创建可还原的 VM 快照。限制面板端口的访问来源。

```bash
test ! -e /usr/local/bin/1pctl
test ! -e /opt/1panel
test ! -e /etc/1panel
test "$(systemctl show 1panel-core.service -p LoadState --value)" = not-found
test "$(systemctl show 1panel-agent.service -p LoadState --value)" = not-found
test "$(systemctl show fleet-agent.service -p LoadState --value)" = not-found
```

上面任何检查不通过则停止。若使用其他 InstallDir 同时检查对应目录。执行原生独立安装脚本：

```bash
cd /root/fleet-beta4/universal
sh ./dependencies.sh --plan
# 缺少依赖时，先通过可信本地仓库安装。联网机器才考虑 --apply。
sh ./install-standalone.sh --role core --base-dir /opt --port 18080 --language zh
```

该脚本自动选择架构、安装原生 Core/Agent、生成初始面板入口与密码、初始化 Fleet CA 和 Control Plane ID，保留两种架构的远程安装二进制。它不是自动安装 Docker 的脚本。保存输出中的面板端口、入口、用户名及随机密码，不要贴到公开日志。首次登录后立即修改密码，启用 HTTPS，使用可信证书或独立核对自签名证书的指纹。旧安装脚本生成的 1pctl 含初始账号信息，限制该文件访问权限。

```bash
chmod 0700 /usr/local/bin/1pctl
systemctl status 1panel-core.service 1panel-agent.service --no-pager
test -S /etc/1panel/agent.sock
1pctl user-info
```

Core 单独运行时无需启动 fleet-agent.service。若原生服务没有正常创建所需数据库或 socket，查看 journalctl；不要创建假数据库。原生 1pctl 的版本字段可能显示安装脚本默认 v9.9.9，并不代表 Fleet 发行版本，实际以签名清单、发行版本及构建 revision 为准。

备份 /etc/1panel/fleet-ca（包含 CA 私钥和 control-plane-id），并在安全介质保留整个主控配置。继续第 6 节配置 Updater，再纳管节点。

## 5. 全新部署子节点（AMD64 / ARM64）

同样先执行第 4 节的空白检查和第 3 节验签。注意子节点不会启用 Core 面板。

```bash
cd /root/fleet-beta4/universal
sh ./dependencies.sh --plan
sh ./install-standalone.sh --role agent --base-dir /opt
chmod 0700 /usr/local/bin/1pctl
systemctl is-active 1panel-agent.service
test -S /etc/1panel/agent.sock
```

保存终端 JSON 中的 csr 以及指纹。若需重新读取已有 CSR（不会重新生成密钥）：

```bash
/usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent csr
```

在主控 HTTPS 面板进入多服务器管理，创建节点邀请，填写节点名称、可达私网 HTTPS 地址（例如 https://10.0.0.2:9443）并提交 CSR。核对指纹，批准、签发 Agent 证书、导出 fleet-pairing.json，同时独立记录 Core CA 的 64 位 SHA256 指纹。配对证书指纹不是第 3 节的发布公钥指纹，两者不可混用。

通过可信渠道把配对文件上传到子节点 /root/fleet-beta4，设置权限后安装：

```bash
chmod 0600 /root/fleet-beta4/fleet-pairing.json
read -r -p '输入独立核对的64位 CA SHA256 指纹: ' CA_FP
sh /root/fleet-beta4/universal/install.sh \
  /root/fleet-beta4/fleet-pairing.json "$CA_FP"
systemctl status fleet-agent.service --no-pager
/usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent check-pairing
```

在防火墙仅允许 Core 私网地址访问实际配对端口，再由 Core 执行探测。若配对已经导入、启动失败，保留身份及配对，查明原因后使用受信任的 activate.sh；不要再次运行 install.sh 覆盖配对。

### beta.4 原始发布包兼容问题：全新子节点遗留 Core unit

> 开发分支已修正 install-standalone.sh：agent 角色不再安装 Core unit、Core 二进制或 CA 工具，生成的 1pctl 也不再操作 Core。安装前发现已有 Core unit、CA 或数据库会拒绝，而不是自动删除。以下人工处理仅适用于原始 beta.4 签名包；该已发布包未被覆盖，修复需随新的签名发行版交付。

发布版 install-standalone.sh 在 agent 角色也会安装 1panel-core.service 文件（但不启动）。install-updater.py 会拒绝任何已加载 Core unit 的子节点。必须先检查并处理。

**下面操作仅限本节刚安装的空白子节点**，确认 Core 从未启动、没有 Core 数据库，且该 unit 与本次包完全相同。已有集群的 Core unit 不适用，不能随意删除。建议保留备份而非直接 rm。

```bash
systemctl show 1panel-core.service -p LoadState -p ActiveState -p MainPID -p UnitFileState
test "$(systemctl show 1panel-core.service -p ActiveState --value)" = inactive
test "$(systemctl show 1panel-core.service -p MainPID --value)" = 0
test "$(systemctl show 1panel-core.service -p UnitFileState --value)" = disabled
test ! -e /opt/1panel/db/core.db
test ! -e /etc/systemd/system/1panel-core.service.d
test ! -L /etc/systemd/system/1panel-core.service
cmp /etc/systemd/system/1panel-core.service /root/fleet-beta4/universal/1panel-core.service
```

只有所有条件均成立且管理员确认该文件确为本次全新安装所留，才执行：

```bash
test ! -e /root/fleet-beta4/unused-core.service
mv /etc/systemd/system/1panel-core.service /root/fleet-beta4/unused-core.service
systemctl daemon-reload
systemctl show 1panel-core.service -p LoadState
# 必须为 not-found；否则停止，检查其他 unit 来源。
```

这是发布版脚本的已知限制，并非自动修复功能。若条件不满足，不要删除 unit 或数据库；应单独检查布局或等待修复后的安装器。随后执行第 6 节。

## 6. 初始化 beta.4 独立 Updater（新部署或人工迁移成功后）

**只有本机实际运行的组件已经是 beta.4，且健康检查通过，才能将 initialVersion 设为 beta.4。** 不得在旧版本上填写此值来跳过迁移。检查 InstallDir/1panel/db 内已有 agent.db、task.db、alert.db；Core 另外需要 core.db。安装器要求对应服务已经运行，文件和目录受 root 保护。

### 6.1 Core

```bash
python3 /root/fleet-beta4/universal/install-updater.py \
  --stage /root/fleet-beta4/universal --role core --base-dir /opt \
  --core-port 18080 --current-version v0.1.0-fleet-beta.4 \
  --public-key /root/fleet-beta4/fleet-release.pub \
  --offline --confirm-trusted-stage
```

上述仅预检。检查输出及既有配置，确认无误后重复同一命令加 --apply。互联网环境如需 GitHub 在线检测，预检和正式执行均去掉 --offline；纯内网保留。若既有文件不同，安装器会拒绝，不能删除冲突文件强行继续。

```bash
python3 /root/fleet-beta4/universal/install-updater.py \
  --stage /root/fleet-beta4/universal --role core --base-dir /opt \
  --core-port 18080 --current-version v0.1.0-fleet-beta.4 \
  --public-key /root/fleet-beta4/fleet-release.pub \
  --offline --confirm-trusted-stage --apply
systemctl daemon-reload
systemctl restart 1panel-core.service
systemctl status 1panel-core.service fleet-updater.timer --no-pager
```

Core 端口须与实际端口一致，否则以后健康检查失败。初始版本、端口和路径一旦写入独立配置，后续变更应由管理员审核并保留备份。

### 6.2 子节点

已完成配对，Core unit 已确认为 not-found 后执行预检：

```bash
python3 /root/fleet-beta4/universal/install-updater.py \
  --stage /root/fleet-beta4/universal --role agent --base-dir /opt \
  --current-version v0.1.0-fleet-beta.4 \
  --public-key /root/fleet-beta4/fleet-release.pub --confirm-trusted-stage
```

通过后执行：

```bash
python3 /root/fleet-beta4/universal/install-updater.py \
  --stage /root/fleet-beta4/universal --role agent --base-dir /opt \
  --current-version v0.1.0-fleet-beta.4 \
  --public-key /root/fleet-beta4/fleet-release.pub --confirm-trusted-stage --apply
systemctl daemon-reload
systemctl restart fleet-agent.service
systemctl status fleet-agent.service fleet-updater.timer --no-pager
```

旧 Fleet Agent unit 若缺少 -update-pubkey-file 参数，须先审核实际 unit，保留原参数并安全补齐；不要盲目覆盖。发布公钥路径 Core 为 /etc/1panel/fleet-release.pub，子节点为 /etc/1panel/fleet-agent/update.pub。若已有不同公钥，停止并核实，不自动轮换。

### 6.3 可选增强及验证

已有 drop-in 保留。根据业务需要审核通用包内 fleet-core-scheduler.conf、fleet-agent-tasks.conf、fleet-agent-lease.conf、fleet-agent-renewal.conf 及 Docker override。先在 Core 启用授权租约、确认刷新正常，再在 Agent 强制租约；否则管理请求会失败关闭。开启 Docker 管理意味着扩展管理权限，按实际需求配置，不是默认必做。

可将本次已验签的 beta.4 包导入正式缓存作为版本记录（不是再安装 beta.4）：

```bash
cd /root/fleet-beta4
# Core 用此公钥；子节点改成 /etc/1panel/fleet-agent/update.pub
PUB=/etc/1panel/fleet-release.pub
/usr/local/sbin/fleet-updater -cache /var/lib/1panel-fleet-releases \
  -pubkey-file "$PUB" -manifest fleet-release.json \
  -archive "$PWD/1panel-fleet-linux-all-fb3675b7b0865b0fca248d1184d90796ee28b88c.tar.gz" import
/usr/local/sbin/fleet-updater -cache /var/lib/1panel-fleet-releases \
  -pubkey-file "$PUB" list
```

不要对同版本提交安装任务。beta.4 自带明确迁移路径白名单，未来 beta.5 等版本需先发布经过审核的新兼容策略和 Updater，不是任何更高签名版本都可自动升级。

## 7. beta.1 之前版本直接迁移到 beta.4（人工冷迁移验收）

这不是全新部署。不得使用 install-standalone.sh 替换现有安装，不得先初始化新 CA 或重新注册现有节点。先在完整克隆集群上证明数据库迁移、证书配对、原生 API、故障回滚都正常，再决定生产迁移。若任一条件不满足，停止直升，选择经验证的中间迁移方案。

### 7.1 备份和环境核对

- 保存原始版本、二进制哈希、unit/drop-in、1pctl、真实 InstallDir、面板端口。
- 保存完整可恢复 VM/整机备份；额外备份 /etc/1panel、实际 Core CA 目录、节点私钥、配对文件、所有原生数据库、应用及 Docker 持久化数据、任务和审计记录。保护私钥，不上传 Git。
- 确认没有 Updater 配置和未解决的升级事务；若已经存在，必须另行审查。
- 确认标准路径：/usr/local/bin/1panel-agent、Core 上的 /usr/local/bin/1panel-core、已有 Fleet Agent 的 /usr/local/sbin/fleet-agent。确认二进制不是软链，服务实际执行这些文件。原生数据库必须真实存在，不创建空文件。
- 第 3 节的 native 暂存已经验签。保留旧 CA 和注册信息、原始 unit、控制面 ID。
- 停止管理入口及异步任务，排空所有写入者。SQLite 快照不包含业务应用数据、配置、CA、服务定义；完整备份不可省略。

### 7.2 停止服务

Core 如已运行 Fleet Agent，先停它；再停 Core、Native Agent。纯子节点只停 Fleet Agent、Native Agent。以下按真实存在的 unit 执行，不要把示例中的 Core 命令用在纯子节点。

```bash
# Core 三服务布局：
systemctl stop fleet-agent.service
systemctl stop 1panel-core.service
systemctl stop 1panel-agent.service
# 若 Core 没有 Fleet Agent，省略第一条。
# 子节点只执行：
# systemctl stop fleet-agent.service
# systemctl stop 1panel-agent.service
```

若任一服务停止失败，禁止继续。检查不存在其他原生进程、计划任务或外部数据库写入。保留 Docker 业务运行与否由各业务一致性要求决定，而不是由面板升级自动决定。

### 7.3 角色化快照、替换和回滚

发布版 native-upgrade-transaction.py 的 CLI 默认针对全部三服务及 core.db；纯子节点不能直接套用默认参数。下面包装器使用发布版已经存在的角色化函数参数，不更改版本账本，不跳过完整性校验。只允许在克隆验证通过、标准布局且所有写入者已停时运行。

将以下保存为 /root/fleet-beta4/cold-migrate.py：

```python
import importlib.util
import os
import subprocess
import sys
from pathlib import Path

root = Path("/root/fleet-beta4")
base = Path(os.environ["BASE_DIR"]).resolve(strict=True)
role, arch = os.environ["ROLE"], os.environ["ARCH"]
if os.geteuid() != 0 or role not in ("core", "agent") or arch not in ("amd64", "arm64"):
    raise SystemExit("Invalid root / role / architecture")
if sys.argv[1:] not in (["snapshot"], ["apply"], ["rollback"]):
    raise SystemExit("Use snapshot, apply or rollback")

def load(name):
    path = root / "universal" / (name + ".py")
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod

def state(unit):
    p = subprocess.run(
        ["systemctl", "show", unit, "-p", "LoadState", "-p", "ActiveState", "-p", "MainPID"],
        capture_output=True, text=True, timeout=15)
    fields = dict(line.split("=", 1) for line in p.stdout.splitlines() if "=" in line)
    if p.returncode and fields.get("LoadState") != "not-found":
        raise RuntimeError("Cannot inspect " + unit)
    return fields

services = ["1panel-agent.service"]
bins = [Path("/usr/local/bin/1panel-agent")]
mandatory = {"agent.db", "task.db", "alert.db"}
if role == "core":
    services.append("1panel-core.service")
    bins.append(Path("/usr/local/bin/1panel-core"))
    mandatory.add("core.db")
    if state("fleet-agent.service").get("LoadState") != "not-found":
        services.append("fleet-agent.service")
        bins.append(Path("/usr/local/sbin/fleet-agent"))
else:
    if state("1panel-core.service").get("LoadState") != "not-found":
        raise RuntimeError("Agent role cannot contain a loaded Core unit")
    services.append("fleet-agent.service")
    bins.append(Path("/usr/local/sbin/fleet-agent"))

def check():
    for unit in services:
        if state(unit) != {"LoadState":"loaded", "ActiveState":"inactive", "MainPID":"0"}:
            raise RuntimeError("Writer not fully stopped: " + unit)

snap = load("native-upgrade-snapshot")
tx = load("native-upgrade-transaction")
backup = root / "snapshot"
check()
if sys.argv[1] == "snapshot":
    print(snap.snapshot(base, backup, check=check, binaries=bins, mandatory=mandatory))
elif sys.argv[1] == "apply":
    print(tx.apply_upgrade(root / "native", backup, arch, check=check,
                           binaries=bins, mandatory=mandatory))
else:
    print(tx.rollback_upgrade(backup, base, check=check, binaries=bins,
                              mandatory=mandatory))
```

执行：

```bash
cd /root/fleet-beta4
export ROLE=core       # 纯子节点改为 agent
export BASE_DIR=/opt   # 改为本机真实 InstallDir
case "$(uname -m)" in
  x86_64) export ARCH=amd64 ;;
  aarch64) export ARCH=arm64 ;;
  *) exit 1 ;;
esac
python3 cold-migrate.py snapshot
```

检查 snapshot/SNAPSHOT.json 的 state=cold_snapshot_verified，并将完整快照安全复制至独立备份位置后，才执行：

```bash
python3 cold-migrate.py apply
```

确认 snapshot/TRANSACTION.json 的 state=upgrade_applied。该操作只替换已有的匹配角色组件，不创建不存在的服务、不替换 CA、不启动服务。若旧子节点已有未使用的 Core unit，包装器会拒绝；请核对其历史及数据，不套用全新机清理命令。发布版冷迁移工具不覆盖 fleet-ca CLI 或主控远程安装用二进制目录。如需更新它们，迁移验收后另行备份旧文件，使用已验签的对应架构组件替换，不能因此重新初始化 CA。

启动 Native Agent，再启动 Core（仅 Core 主机），最后启动原有 Fleet Agent（仅已有该服务的机器）。

```bash
systemctl start 1panel-agent.service
# Core 主机：
# systemctl start 1panel-core.service
# 已有 Fleet Agent 的机器：
# systemctl start fleet-agent.service
```

按照实际角色执行注释中的对应命令。确认服务、登录、数据库、原有节点身份及 mTLS 探测均正常。新二进制启动时可能执行原生数据库迁移，**beta.1 前至 beta.4 的实际 schema 兼容性未经证明**，不能仅凭 systemctl active 判定成功。检查迁移日志、实际表结构及关键业务数据；SQLite quick_check 不是业务行一致性证明。

建议顺序：克隆集群一台子节点先验证，再验证其他子节点和主控。早期 Core 与 beta.4 的混合通信不保证兼容；如有异常，停止逐台滚动，在隔离环境证明完整集群迁移，必要时安排整个集群同一维护窗口。待实际新版本完全确认后，才按第 6 节初始化 Updater。

### 7.4 人工迁移失败回滚

如果新版启动失败、数据库迁移异常、身份或业务验证失败，停止对应全部服务，确认全部写入者已停止；先保护故障现场、独立备份迁移后的数据。恢复冷快照可能丢失快照之后的变更。

```bash
# 重新设置第 7.3 节 ROLE、BASE_DIR、ARCH，停止实际服务后：
cd /root/fleet-beta4
python3 cold-migrate.py rollback
```

同时恢复与原版本配套的 unit/drop-in、1pctl、CA 配对和配置（仅在实际改变时，从独立备份恢复），确认未启用新的 Updater timer 或新版任务；再按原服务顺序启动并复核。完整整机快照为最终恢复手段。不要只换回旧二进制而继续使用已迁移的数据库，也不要因恢复数据库而重发之前结果未知的任务。

## 8. 安装验收与纯内网统一管理

```bash
systemctl status 1panel-agent.service --no-pager
test -S /etc/1panel/agent.sock
systemctl status fleet-updater.timer --no-pager
journalctl -u fleet-updater.service -n 100 --no-pager
# 按实际角色查看：
# journalctl -u 1panel-core.service -n 100 --no-pager
# journalctl -u fleet-agent.service -n 100 --no-pager
```

逐节点检查：

- Core HTTPS 登录正常，原来的用户、节点、证书及应用数据保留；新安装时新节点注册和探测正常。
- 核对运行二进制哈希与 native/SHA256SUMS、发行版本和 revision；在集群页面确认节点身份、架构、在线状态、原生 API。
- 测试非关键容器的查询、文件传输、持久化任务；不要直接用生产容器测试删除或恢复。
- 升级中心能显示当前版本、已验签缓存、Updater 状态；纯内网模式不出现在线获取入口，后端禁止在线检测下载。
- 未来使用另一个已审核兼容的更高签名版本验证浏览器上传、分片续传、分发与逐节点安装，再在任务排空后升级 Core。beta.4 同版本不能用于真正升级验收。
- 真实故障演练必须验证断网、磁盘不足、迁移失败及断电后的恢复，不以 CI 通过代替实际系统验收。

## 9. 常用运维、恢复和限制

独立 Updater 配置 /etc/1panel/fleet-updater.json，正式缓存 /var/lib/1panel-fleet-releases，事务 /var/lib/1panel-fleet-upgrade-jobs，快照 /var/lib/1panel-fleet-upgrade-work。目录和记录应受 root 保护。

升级中断后检查 job JSON 与 .events，不擅自删记录解锁。对由新版独立 Updater 创建的事务：

```bash
python3 /usr/local/lib/1panel-fleet/fleet-updater-runner.py \
  --recover JOB_ID --confirm-maintenance
```

该命令仅在提交账本和真实健康可验证时确认成功。未提交事务需要明确授权冷回滚，先备份当前数据并核实快照：

```bash
python3 /usr/local/lib/1panel-fleet/fleet-updater-runner.py \
  --recover JOB_ID --recover-mode rollback \
  --confirm-maintenance --confirm-rollback-data-loss
```

历史快照清理默认只预览：

```bash
python3 /usr/local/lib/1panel-fleet/fleet-updater-runner.py --prune-history
```

确认预览无误再加 --apply-prune --confirm-maintenance。不要直接 rm 未知事务、当前版本、缓存引用或恢复快照。

Updater 自身升级仍是受控本地 root 维护，参见 [BETA4_RELEASE.md](BETA4_RELEASE.md)。beta.4 尚无全自动远程 Updater 自替换、完整原生异步任务隔离、多 Core HA、外部通知保证和真实早期版本跨迁移认证。安装及迁移命令不能承诺零停机。全新部署的 agent Core unit 遗留问题需要后续修复安装器，当前手册只提供条件严格的人工处理方法。

相关文档：[部署基础](DEPLOY_ZH.md) · [离线包](OFFLINE.md) · [升级中心](RELEASE_CENTER.md) · [beta.4 发布说明](BETA4_RELEASE.md)。


## 10. 旧 dev 安装的自动冷迁移桥（目标修复版）

新增 `scripts/fleet-agent/migrate-legacy.py`，从可信的新源码 checkout 获取本脚本及同目录依赖（不要执行未经验证的下载文件）。本版目标固定为 v0.1.2-fleet-beta.4（仅使用正式签名资产），复用其独立 verifier。仅支持标准的 systemd 原生布局、已运行的服务、无旧 Updater 的安装。不能把 `v2.5.1 dev` 冒充 beta.4，也不能用于任意未知布局。请将可信源码和下载资产复制到 root 所有、父目录不可被其他用户写入的目录；每次使用独立空白 0700 work 目录。先在隔离克隆集群上执行默认只读预检（会写入工作目录），然后用实际克隆验证过的 `plan.json` 作为 `--review`，不得在生产首次试错。

```bash
install -d -m 700 /root/fleet-legacy-plan
python3 /root/trusted-source/scripts/fleet-agent/migrate-legacy.py \
  --base-dir /opt --core-port 18080 --work /root/fleet-legacy-plan \
  --archive /root/fleet-fix1/PACKAGE.tar.gz \
  --manifest /root/fleet-fix1/fleet-release.json \
  --public-key /root/fleet-fix1/fleet-release.pub --sha256 "$SHA"
```

按实际安装目录及 Core 端口填写，纯子节点不传 `--core-port`。在隔离克隆上使用相同参数、新空工作目录及 `--apply --review /root/fleet-legacy-plan/plan.json --clone-rehearsal --confirm-full-backup --confirm-writers-isolated`。生产环境将 `--clone-rehearsal` 换为 `--confirm-clone-tested`，且使用克隆验证通过的原始 plan。生产执行前必须完整可恢复整机备份，隔离外部写入、管理入口和任务调度，确认克隆同源二进制与 schema、数据和配对验收通过。桥检查签名、运行哈希、schema 指纹、快照和本地健康；替换失败自动尝试冷回滚。进入 Updater 初始化后失败不会自动降级，保留 `migration.json` 与 `snapshot`，需要人工恢复。中断不自动重放。`local_verified` 仅表示本地检查通过，仍须验证远程 mTLS、业务数据和 CA；未覆盖非标准布局、配置/CA 自动恢复、Fleet CA CLI/远程部署资产升级和真实混合集群迁移验收。

主机级保留标记 `/var/lib/1panel-fleet-legacy-migration/work.json` 记录工作目录，避免不同工作目录并发执行或中断后重新执行。保留标记不得自动删除；仅在完整核实事务、必要时恢复整机后，由管理员决定后续操作。


### 10.1 自动识别与中断恢复

`python3 migrate-legacy.py --doctor` 可在可信源码目录内只读探测旧版真实布局，不下载资产、不停止服务。

新版桥默认从运行中的 Native Agent/Core 打开的 SQLite 文件识别实际 InstallDir，从 core.db 的 ServerPort 读取端口，从 1pctl 和 SystemVersion 获取旧版本。可省略 --base-dir 和 --core-port；显式参数必须与运行实例一致。若 dev app.yaml 与 1pctl 不一致则拒绝迁移，不猜测、不改写凭据。启动新版后再次核对实际打开的数据库路径。

工作目录额外包含 root-only configuration.tar 和 SHA256 记录，备份 /etc/1panel、1pctl、conf/secret、当前 unit/drop-in 和通过 PANEL_FLEET_CA_DIR 指定的 Core CA（符号链接不跟随，特殊文件不归档）。完整整机备份仍必需；归档不代表任意配置布局均可自动恢复，不要将其上传或公开。

使用原工作目录和同一份可信发布资产参数，可追加 --status 查看事务；若组件替换阶段中断，可追加 --recover rollback --confirm-full-backup --confirm-writers-isolated --confirm-rollback-data-loss 执行经确认的冷回滚。若 Updater 初始化阶段失败，可追加 --recover provision --confirm-full-backup --confirm-writers-isolated 在重新验签且新版二进制、数据库与事务一致时继续初始化。恢复不会跨过不同阶段，不删除主机标记，不中断正在执行的 Updater job，也不会在初始化开始后自动降级。冷回滚可能丢失快照后的数据，先备份故障现场。其他阶段仍需人工核查。真实远程 mTLS 与业务数据验收仍为必需。

迁移桥使用可信 checkout 内的新版 install-updater.py（不运行下载包中的旧安装脚本），先部署 Updater 文件但不启用 timer，待原生服务重启、数据库实际路径、schema、正式缓存导入以及无排队任务全部核验后再启用。状态查询可独立运行：`python3 migrate-legacy.py --work /root/实际迁移目录 --status`，不再需要下载资产参数。

### 10.2 冷配置备份及阶段化恢复

配置路径在旧服务运行时识别，但配置归档在所有服务停止后创建。回滚时先验证归档 SHA256、限定归档路径、拒绝路径穿越、拒绝变化的链接和目录元数据，再原子恢复原有普通文件（CA、证书、1pctl、配置和 unit），最后 daemon-reload。不会删除升级后新出现的文件，不自动处理硬链接或目录变更；这些情况仍须独立整机恢复。若中断发生于替换前，使用原事务和可信资产参数追加 `--recover restart --confirm-full-backup --confirm-writers-isolated`，仅当旧二进制与 schema 指纹仍一致才重启旧服务，不恢复数据库，不执行升级。生产机需确认管理入口及所有外部写入者仍被隔离。

### 10.3 Web 升级任务进度

升级中心直接显示最近 100 条调度记录中的分发/安装任务、持久化字节进度、阶段、结果及节点审计事件，并定时只读刷新下载分片和主控事务。主控离线时保留上次记录并退避；关闭页面停止轮询，不影响后台任务。仍以持久化任务中心和独立 Updater 日志为最终依据，不自动重发未知升级。

Updater 延迟激活模式下，文件发布或 daemon-reload 失败时，仅补偿删除本次调用新建且内容、权限未变的文件，不删除已有文件或缓存目录。断电中断可继续按原事务执行 provision 恢复；不会盲目清理不确定状态。

新版独立 verifier 对 native stage 拒绝给出分类原因（架构、绝对路径、父目录 0700/所有权/链接、目标已存在、组件扫描、签名和 BUILD-INFO）。不降低原始验证条件。旧发行包内的 verifier 不会自动获得新版错误提示。

### 10.4 可信管理员拥有的 InstallDir（如 /mydata）

默认仍拒绝非 root 所有的路径。若仅 InstallDir 归完全可信、已具有等价 root 管理权限的管理员（如本机 sudo 管理员 ubuntu），通过 `stat -c '%u %U %a %n' /mydata /mydata/1panel /mydata/1panel/db` 核对实际 UID 及权限，然后在新版可信迁移目录执行 `sudo python3 migrate-legacy.py --doctor --trusted-base-owner "$(id -u ubuntu)"`。计划、克隆演练、生产执行及恢复都必须使用相同数值 UID。例外仅适用于 InstallDir 自身，1panel 子树的受检路径及数据库必须仍由 root 拥有且无 group/world 写入，拒绝链接和目录身份漂移。配置持久化到 root 管理的 Updater 配置供后续升级使用，不执行 chown/chmod 数据盘。不支持不可信的目录所有者：即使目录本身为 0755，其所有者也能替换子目录，路径检查不是对该所有者的安全隔离。若不满足条件应保持拒绝，不要绕过。
