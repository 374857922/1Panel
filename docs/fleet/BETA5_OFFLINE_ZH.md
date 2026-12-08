# beta.5 完全离线安装（开发候选）

目标：在已有 Docker Engine、Compose V2 的空白 systemd Linux 主机，提供发行版专用的完整安装介质。目标机不访问 APT 外部源、不下载 Docker、不修改原有软件源或防火墙。

第一阶段支持 Ubuntu 22.04 / 24.04、Debian 12，amd64 / arm64。RPM 系统、国产发行版必须按实际版本单独制作并实测，禁止混用。构建机需要联网，目标机需要基本 POSIX shell、tar、sha256sum、APT/dpkg、util-linux/unshare、systemd；不能在缺少这些引导工具的裸系统上自举。Python 及常用工具由介质补齐。已有 Docker 和 Compose 不升级不重装。防火墙保留现状，应用镜像不包含在依赖包内。

## 安装

只从独立可信渠道获取外层介质 SHA256，核对后再解包至 root 私有的新目录；不能只信同一个不可信介质附带的摘要。核验全部文件 SHA256SUMS 后执行 `sh dependencies.sh --plan`（不安装、不访问网络）。确认无已有面板、备份原系统、防火墙限制管理来源，运行 `sudo sh install.sh /opt 18080`。APT 使用临时本地 file 源和隔离网络命名空间，拒绝包删除和已安装包升级；若目标系统补丁版本不兼容，停止并为该系统制作匹配介质，不使用强制安装。包维护脚本具有 root 权限，介质必须可信。初始部署后确认 Core/Agent、Socket、登录、HTTPS、业务 Docker 服务，另按发行版文档初始化 Updater。

## 验收和限制

需要实际断网的全新 VM（每种发行版/架构）验收：缺少 Python/zip/unzip 等依赖、重复检测、架构不匹配、介质篡改、依赖缺失/冲突、重启和恢复。容器内 APT 依赖闭包测试不能证明 systemd 实机安装。安装器在服务首次启动前写入 PANEL_OFFLINE 和 PANEL_FLEET_RELEASE_OFFLINE，禁用应用商店首次同步和 ACME 自动账户创建；其他后台任务以及显式在线 API 的全局网络隔离仍需单独审查和断网验收。此分支为开发候选，不能作为已发布生产版本使用。
