# beta.5 信创适配（P0，开发候选）

目标基线：银河麒麟高级服务器 V10 SP3 2403（不考虑 V7/V8、旧 SP）；统信 UOS Server V20 A/E（RPM）、D（DEB）；openEuler 22.03 LTS SP4、24.03 LTS SP4。优先 x86_64/aarch64（含鲲鹏、飞腾及 x86 兼容平台），LoongArch64 暂不在现有发布架构中。发行版具体构建、SP、架构必须匹配，不能跨厂商混用软件源。

RPM 路径使用 DNF 原生事务，仅安装缺失包，拒绝删除或替换已安装 RPM；仅本地源、网络命名空间隔离，要求已有厂商信任密钥，不自动导入密钥。保留 SELinux 与系统 Python。麒麟 V10 SP3 2403 官方更新仓库仍提供厂商维护的 Python 3.7.9，因此 Fleet 将路径兼容 API 回移至 Python 3.7，运行时检测 sqlite3.backup 与 ssl，保留厂商原生解释器及 DNF bindings，不降级其他系统的 Python 3.9 基线。旧版 CPython 测试容器仅用于回归，不作为生产运行时交付。厂商实机及补丁基线仍需验收。

openEuler 官方容器矩阵已接入 Actions（四个架构/版本组合），计划验证真实断网 RPM 安装，不是 systemd 真机认证。麒麟 V10 和 UOS V20 应在可信厂商容器或授权 VM 验证；构建机只使用批准的厂商软件仓库。厂商镜像或仓库不可用时不发布兼容声明。UOS D 已接入专用 DEB profile 检查及构建入口（FLEET_VENDOR_PROFILE=1），仍需真实厂商镜像验证。正式安装前还需真实 VM 验证 Core/Agent、登录、文件、Compose、原业务容器、防火墙、重启、失败恢复、Updater。当前分支仅开发候选。

## 厂商 CI 接入

独立 `fleet-vendor-offline.yml` 使用官方镜像的固定 `@sha256:` 摘要作为仓库 Actions Variables（`KYLIN_V10_AMD64_IMAGE`、`KYLIN_V10_ARM64_IMAGE`、`UOS_V20_{A,E,D}_{AMD64,ARM64}_IMAGE`）。必须核对镜像的版本和版型，镜像内软件源须为对应厂商授权源。没有配置时标记 NOT TESTED 并令对应 Job 失败。该工作流不持有签名密钥、不会发布厂商安装包；测试使用断网容器中的真实 APT/DNF。可以在具备授权镜像的构建机手工运行 `sh scripts/offline-kit/test-vendor-image.sh IMAGE@sha256:DIGEST kylin rpm kylin-v10-amd64`。V10 SP3 2403 官方更新源参见 https://update.cs2c.com.cn/NS/V10/V10SP3-2403/ 。

## 官方镜像来源与实机验收

- 麒麟软件官方基础镜像中心：https://cr.kylinos.cn/zh/image?imgType=base （选择 V10 SP3 2403 对应架构）。
- 统信官方镜像中心：https://uoscr.chinauos.com （选择 V20 Server 实际 A/E/D 版型与架构）。
- 不使用未经核实的第三方镜像作为交付依据。需要人工确认官方拉取地址、授权与 OCI digest，再配置 Actions Variables；A/E 即使同为 RPM 也不得互相冒充。测试工具检查 /etc/os-version 的 EditionName 和 SystemName，拒绝不同版型、架构。若厂商镜像省略 metadata，需要先核实真实系统字段，不能伪造元数据通过测试。
- scripts/offline-kit/check-media.py 在最小化 RPM 系统上无需 find/xargs；原有 DEB shell 校验器将这些工具列为引导要求。独立快测验证脚本语法和介质权限/篡改/额外文件/软硬链接，不替代真实 DNF 与 VM 验收。

## 主开发分支集成

主开发分支 push 运行 DEB/RPM 断网依赖矩阵、Python 兼容及快测，但不发布或签名 beta.5 完整介质；签名制品仍由专用候选分支流程控制。RPM 事务由厂商 Python 调用 Linux unshare 系统调用进入独立网络命名空间，若隔离失败则拒绝事务；不再要求缺失的 util-linux 在自身安装之前已提供 unshare 命令。此修复须经 CI 与实机确认。

## 候选镜像诊断（非交付验收）

主开发分支同时运行严格的厂商 digest 矩阵和独立候选镜像诊断。候选镜像来自公开资料：麒麟官方目录 https://cr.kylinos.cn/zh/image?imgType=base 、统信 A 版候选地址 https://www.cnblogs.com/xiao-xin-net/p/18916680 、E 版第三方测试镜像 https://hub.docker.com/r/macrosan/uos 。候选镜像先拉取匹配架构并记录实际 OCI digest，再调用原有版型检查和真实断网包管理测试。未经管理员独立核实的 digest 不得写入正式验收变量；第三方 E 版测试不等于厂商认证。诊断 workflow 不持有签名密钥、不上传安装介质、不改写软件源。UOS D 仍需可信镜像。拉取、授权、仓库、版型或断网事务失败均不得记为通过。
