# beta.5 信创适配（P0，开发候选）

目标基线：银河麒麟高级服务器 V10 SP3 2403（不考虑 V7/V8、旧 SP）；统信 UOS Server V20 A/E（RPM）、D（DEB）；openEuler 22.03 LTS SP4、24.03 LTS SP4。优先 x86_64/aarch64（含鲲鹏、飞腾及 x86 兼容平台），LoongArch64 暂不在现有发布架构中。发行版具体构建、SP、架构必须匹配，不能跨厂商混用软件源。

RPM 路径使用 DNF 原生事务，仅安装缺失包，拒绝删除或替换已安装 RPM；仅本地源、网络命名空间隔离，要求已有厂商信任密钥，不自动导入密钥。保留 SELinux 与系统 Python。当前 Python >=3.9 和 DNF bindings 属于基线要求，不满足时拒绝，不能假设所有 V10/UOS V20 构建均满足。

openEuler 官方容器矩阵已接入 Actions（四个架构/版本组合），计划验证真实断网 RPM 安装，不是 systemd 真机认证。麒麟 V10 和 UOS V20 应在可信厂商容器或授权 VM 验证；构建机只使用批准的厂商软件仓库。厂商镜像或仓库不可用时不发布兼容声明。UOS D 已接入专用 DEB profile 检查及构建入口（FLEET_VENDOR_PROFILE=1），仍需真实厂商镜像验证。正式安装前还需真实 VM 验证 Core/Agent、登录、文件、Compose、原业务容器、防火墙、重启、失败恢复、Updater。当前分支仅开发候选。
