# beta.5 完全离线安装（开发候选）

目标：在已有 Docker Engine、Compose V2 的空白 systemd Linux 主机，提供发行版专用的完整安装介质。目标机不访问 APT 外部源、不下载 Docker、不修改原有软件源或防火墙。

支持 Ubuntu 22.04 / 24.04、Debian 12、麒麟 V10 SP3 2403、openEuler 22.03/24.03 LTS SP4，amd64 / arm64；必须使用实际系统版本与架构匹配的介质，禁止混用。构建机需要联网，目标机需要基本 POSIX shell、tar、sha256sum、APT/dpkg、util-linux/unshare、systemd；不能在缺少这些引导工具的裸系统上自举。Python 及常用工具由介质补齐。已有 Docker 和 Compose 不升级不重装。防火墙保留现状，应用镜像不包含在依赖包内。

## 安装

只从独立可信渠道获取外层介质 SHA256，核对后再解包至 root 私有的新目录；不能只信同一个不可信介质附带的摘要。核验全部文件 SHA256SUMS 后执行 DEB 执行 `sh dependencies.sh --plan`，RPM 执行 `sh dependencies-rpm.sh --plan`（不安装、不访问网络）。确认无已有面板、备份原系统、防火墙限制管理来源，运行 `sudo sh install.sh /opt 18080`。APT 使用临时本地 file 源和隔离网络命名空间，拒绝包删除和已安装包升级；若目标系统补丁版本不兼容，停止并为该系统制作匹配介质，不使用强制安装。包维护脚本具有 root 权限，介质必须可信。安装器调用受控新装流程，首次启动前写入离线配置、生成 HTTPS 并初始化独立 Updater；安装后仍须检查服务和业务。

## 验收和限制

需要实际断网的全新 VM（每种发行版/架构）验收：缺少 Python/zip/unzip 等依赖、重复检测、架构不匹配、介质篡改、依赖缺失/冲突、重启和恢复。容器内 APT 依赖闭包测试不能证明 systemd 实机安装。安装器在服务首次启动前写入 PANEL_OFFLINE 和 PANEL_FLEET_RELEASE_OFFLINE，禁用应用商店首次同步和 ACME 自动账户创建；其他后台任务以及显式在线 API 的全局网络隔离仍需单独审查和断网验收。此分支为开发候选，不能作为已发布生产版本使用。

## 介质和安装保护

安装目录必须已存在、使用规范绝对路径、由 root 拥有且非组/其他用户可写；不要递归修改已有数据盘所有权。默认检查已有 Updater、Core/Agent 服务及残留路径。介质解包到 /root 下新建 0700 目录（禁止普通用户可写的祖先目录），所有文件须 root 所有、无软/硬链接，并由完整 SHA256SUMS 覆盖。首次安装等待本机 HTTPS 和 Socket 响应，失败保留现场。断网容器测试只模拟 systemd/Docker 命令，实际验证真实 APT 事务；不等于真实主机安装验收。安装依赖期间须排除其他包管理器写入。

## 完整介质签名（含 DEB 包）

构建和断网依赖测试全部通过后，独立签名 Job 对每种外层介质的 `.sha256` 文件使用既有 Ed25519 发布密钥签名，不仅是内部面板组件。只选 `beta5-signed-offline-*` 制品。联网可信管理机提前准备 OpenSSL 3、sha256sum，并核验管理员已有信任锚：

```sh
sha256sum fleet-release.pub
# e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391
# 上述指纹必须与独立保存的可信值一致。
# 将原始 32 字节 Ed25519 公钥转为 DER SPKI：
{ printf '\060\052\060\005\006\003\053\145\160\003\041\000'; cat fleet-release.pub; } > fleet-release.der
ARCHIVE=实际下载的完整介质文件名.tar.gz
openssl pkeyutl -verify -rawin -pubin -keyform DER -inkey fleet-release.der -in "$ARCHIVE.sha256" -sigfile "$ARCHIVE.sha256.sig"
sha256sum -c "$ARCHIVE.sha256"
```

验签与摘要均成功后通过受控介质传输，在内网复核可信摘要，再解包至 root 私有目录。不要在未核验外层签名时运行内置脚本。签名候选制品依然不等于实际 systemd VM 安装验收或生产认证。

## 中断恢复

完整介质入口仅用于空白机，不会覆盖已有安装。若已进入受控新装状态但中断，先核对 `/var/lib/1panel-fleet-install/install.json`，保留原始已验签介质和 `/root/fleet-beta5.*` 暂存目录，使用其中已验证的 `stage/fleet-install.py` 与对应 `stage/fleet-updater-linux-ARCH` 作为 `--verifier`，传入相同 `--bundle`、`--manifest`、`--public-key`、原 `--base-dir`、`--port`、`--offline --fresh-only --yes` 重试。不允许更换版本、路径或离线模式。已完成安装使用发布中心升级；不得执行新装入口覆盖。
