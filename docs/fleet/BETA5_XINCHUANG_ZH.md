# beta.5 信创适配（开发候选）

## 项目交付范围

根据项目实际环境，国产化验收只覆盖银河麒麟高级服务器 V10 SP3 2403、openEuler 22.03 LTS SP4 和 24.03 LTS SP4，每种均覆盖 x86_64/amd64 与 aarch64/arm64。统信 UOS V20 暂不纳入交付、自动测试或发布阻塞范围；保留已有识别和依赖安装代码，但不声明兼容。LoongArch64、麒麟旧版本不在范围内。Ubuntu/Debian 的既有回归测试保留。

发行版实际构建、SP、架构及补丁基线必须匹配，禁止跨厂商混用软件源。RPM 路径使用 DNF 原生事务，仅安装缺失包，拒绝删除、升级或替换已安装包；仅本地源，网络命名空间隔离失败即拒绝执行。保留 SELinux、厂商 Python、原有 Docker/Compose 和防火墙。麒麟厂商 Python 3.7.9 兼容路径保留，运行时检测 sqlite3.backup 与 ssl；不替换系统 Python。

## 自动化测试与发布边界

- openEuler 四组版本/架构组合由 fleet-offline.yml 自动回归；主开发分支不签发完整离线介质。
- 麒麟两组原生架构自动回归由 fleet-vendor-candidates.yml 执行，固定此前从麒麟官方仓库实际拉取并通过断网依赖测试的 OCI digest：cr.kylinos.cn/kylin/kylin-server-init@sha256:970aa22627792722a4a1196ce91644c3493a953029f1df88376a6e4acd0fbf86。此为测试基线，不是管理员生产信任批准。更新 digest 须审查并重测。
- fleet-vendor-offline.yml 改为手动的麒麟独立验收，要求管理员在 KYLIN_V10_AMD64_IMAGE、KYLIN_V10_ARM64_IMAGE 配置批准的厂商镜像 digest。缺失或测试失败必须如实标记；不再因未配置的 UOS 变量阻塞自动回归。
- 所有厂商测试不使用发布签名密钥、不生成正式安装介质、不伪造 OS 元数据或修改厂商源。
- 历史验证：11504a2 的 Actions 48189182964 中麒麟双架构断网依赖测试通过，48189182714 中 openEuler 四组、Ubuntu/Debian 六组以及 Python 兼容性通过。容器模拟 systemd/Docker，不代表整机安装或生产升级认证。

## 下一阶段

正式交付前仍需生成并独立验签匹配的麒麟/openEuler 完整介质，并在真实断网 systemd VM 中验证 Core/Agent、HTTPS、登录、Docker/Compose、文件、SELinux、防火墙保留、重启、失败恢复及 Updater。麒麟官方镜像目录：https://cr.kylinos.cn/zh/image?imgType=base ，更新源：https://update.cs2c.com.cn/NS/V10/V10SP3-2403/ 。禁止将容器级依赖成功描述为完整面板部署成功。

主开发分支 push 执行 DEB/RPM 断网依赖矩阵及 Python/介质安全快测。RPM 事务通过厂商 Python 调用 Linux unshare 系统调用隔离网络，不再要求缺失的 util-linux 先提供 unshare 命令。该路径已有容器级测试，实机仍须确认。

## 完整离线候选发布

v0.1.5-fleet-beta.5 从 release/fleet-beta.5-full 分支构建；麒麟固定此前通过测试的双架构镜像，纳入 RPM 介质矩阵。全部 12 个介质经依赖事务、签名计划预检及独立介质签名后才创建预发布版本。真实 VM 验收仍待完成。


## 后续发行版候选

手动工作流 `fleet-vendor-offline.yml` 已加入统信 UOS V20 服务器 A/E（RPM）和 D（DEB）、龙蜥 Anolis OS 23.4、OpenCloudOS 9，均按 amd64 / arm64 分开验收。维护者须在对应 GitHub Actions 仓库变量配置官方 OCI 镜像 digest。缺少镜像或测试失败会明确阻止该候选通过。依赖事务通过后，再用对应发行版真实 VM 执行断网新装和重启验收。候选不进入现有 12 套签名发布矩阵。

后续发行版按同一流程接入，先确认服务器版本、包管理器、基础架构和厂商依赖源，再新增独立候选。保留实际发行版指纹，不用兼容发行版代测。LoongArch、RISC-V 等架构需要另行补齐面板、Updater、Docker 和 Compose 构建及验证，不能复用 amd64 或 arm64 介质。
