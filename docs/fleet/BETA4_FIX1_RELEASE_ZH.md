# 1Panel Fleet v0.1.1-fleet-beta.4 修复版

Linux AMD64 + ARM64 通用签名预发布版本。保留原始 v0.1.0-fleet-beta.4 的全部发行资产和 Tag，不覆盖旧版本。CI 检查不等于真实混合集群验收。

## 修复内容

- 全新 Agent 角色仅安装原生 Agent、Fleet Agent，不再安装 Core 二进制、Core unit 或 Fleet CA 工具。
- 子节点生成的 1pctl 不再操作不存在的 Core 服务，初始凭据文件权限为 0700。
- 发现已有 Core unit、CA 目录或 Core 数据库时拒绝误装子节点，不自动删除现有数据。
- 增加角色隔离回归测试及明确的 v0.1.0-fleet-beta.4 → v0.1.1-fleet-beta.4 迁移边；禁止降级、同版本重复安装和未经审核的跳级。
- 延续原发布 Ed25519 信任锚，发布时强制核对公钥指纹及完整包二次验签。

## 下载与校验

发布页：https://github.com/374857922/1Panel/releases/tag/v0.1.1-fleet-beta.4

下载该页的通用 tar.gz、.sha256 和 fleet-release.json。必须核对发布 Tag 对应的提交及 GitHub Release 资产公布的 SHA256；从同一不可信镜像取得的哈希不能代替独立可信摘要。另从该 Tag 的可信源码获取 scripts/fleet-agent/verify-offline.py。公钥仍使用管理员已持有的可信 beta.3/4 公钥（原始32字节 SHA256 为 e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391）。不需要重新生成或分发私钥。

以下命令在 root shell 执行，先把下载文件、可信 verifier、公钥放入新的 root-only /root/fleet-fix1 目录。输入实际发布文件名与独立核对的 SHA256（64位小写十六进制），不是旧版文档固定值：

    cd /root/fleet-fix1
    umask 077
    read -r -p '通用 tar.gz 文件名: ' ARCHIVE
    read -r -p '可信发布 SHA256: ' SHA
    case "$(uname -m)" in
      x86_64) ARCH=amd64 ;;
      aarch64) ARCH=arm64 ;;
      *) exit 1 ;;
    esac
    printf '%s  %s\n' "$SHA" "$ARCHIVE" | sha256sum -c -
    python3 verify-offline.py "$ARCHIVE" --sha256 "$SHA" --arch "$ARCH" --stage /root/fleet-fix1/universal
    install -d -m 700 /root/fleet-fix1/cache
    ./universal/fleet-updater-linux-"$ARCH" -cache /root/fleet-fix1/cache -pubkey-file /root/fleet-fix1/fleet-release.pub -manifest /root/fleet-fix1/fleet-release.json -archive "$PWD/$ARCHIVE" import
    ./universal/fleet-updater-linux-"$ARCH" -cache /root/fleet-fix1/cache -pubkey-file /root/fleet-fix1/fleet-release.pub -digest "$SHA" -stage /root/fleet-fix1/native stage

每步失败立即停止；检查返回发行版本确为 v0.1.1-fleet-beta.4。暂存目录必须不存在。纯内网可在联网管理机下载后离线传输。

## 全新安装（优先使用本版本）

依照 [完整中文部署手册](BETA4_DEPLOY_ZH.md) 的空白机检查、依赖、HTTPS、节点配对和验收流程。使用本页第2节已验证的修复版文件，不能使用旧手册中的固定摘要或旧版版本参数。

Core：

    cd /root/fleet-fix1/universal
    sh install-standalone.sh --role core --base-dir /opt --port 18080 --language zh

子节点：

    cd /root/fleet-fix1/universal
    sh install-standalone.sh --role agent --base-dir /opt

新子节点完成 CSR 配对和 Fleet Agent 激活后，检查 systemctl show 1panel-core.service -p LoadState 的结果为 not-found，无需手工删除 Core unit。若安装器检测到原有 Core 状态而拒绝，不要强制删除。完整手册中原始 beta.4 的 Core unit 清理仅适用于原始发行包已遗留的、经过严格核对的空白子节点。

实际运行本修复版并健康检查通过后，初始化独立 Updater：

    python3 /root/fleet-fix1/universal/install-updater.py \
      --stage /root/fleet-fix1/universal --role core --base-dir /opt \
      --core-port 18080 --current-version v0.1.1-fleet-beta.4 \
      --public-key /root/fleet-fix1/fleet-release.pub --offline --confirm-trusted-stage

先预检，通过后加 --apply；然后重启 Core 使 drop-in 生效。纯内网保留 --offline，联网环境预检和执行时均可去掉。子节点改为 --role agent，去掉 --core-port 18080 与 --offline，完成配对后再初始化并重启 fleet-agent.service。不要把示例目录、端口套在已有不同配置上。

## 已部署原始 beta.4：受控升级

如果原始 beta.4 已正常安装，不需要重新运行 install-standalone.sh。保留原配置、CA、数据库和应用备份。在克隆环境验证后，每台机器先更新独立 Updater，再迁移原生组件。

旧版 Core 和旧版 Go Agent 的兼容检查不认识本修复版，不能假设远程一键升级可用；使用新版独立 Updater 的 root 本地提交路径。每台机器将签名包导入正式缓存，Core 公钥路径 /etc/1panel/fleet-release.pub，子节点为 /etc/1panel/fleet-agent/update.pub：

    cd /root/fleet-fix1
    PUB=/etc/1panel/fleet-release.pub
    /usr/local/sbin/fleet-updater -cache /var/lib/1panel-fleet-releases \
      -pubkey-file "$PUB" -manifest fleet-release.json -archive "$PWD/$ARCHIVE" import

排空任务，停止所有外部写入者；不要杀死正在执行的升级任务。确认真实 Updater 版本。如果现有 generation 是 v0.1.0-fleet-beta.4，执行：

    systemctl disable --now fleet-updater.timer
    systemctl show fleet-updater.service -p ActiveState
    python3 /root/fleet-fix1/universal/upgrade-updater.py \
      --verifier /root/fleet-fix1/universal/fleet-updater-linux-"$ARCH" \
      --digest "$SHA" --current-updater-version v0.1.0-fleet-beta.4 --confirm

只有服务已停止、无未解决事务、generation 更新结果 confirmed 才启用定时器：

    systemctl enable --now fleet-updater.timer
    python3 /usr/local/lib/1panel-fleet/fleet-updater-runner.py \
      --submit "$SHA" --confirm-maintenance

检查独立 job JSON、systemd 日志、运行二进制、SQLite 和主控 mTLS 探测。先测试一台子节点，再剩余子节点，最后 Core。失败或 unknown 不重放，按照 [beta.4 部署手册](BETA4_DEPLOY_ZH.md) 及 [升级中心文档](RELEASE_CENTER.md) 恢复。若旧 beta.4 子节点已遗留 Core unit，须先按原始手册严格核对处理；修复版不会自动删除旧 unit。

beta.2/3 先走原有审核的迁移路径到原始 beta.4，再升级本修复版。beta.1 之前不支持自动跳级；人工冷迁移仅限完成克隆演练后使用完整手册第7节的角色化方法，替换为本修复版已验签 native 暂存和真实 initialVersion。未经过验证不得在生产直接执行。

本版仍为 beta，未宣称完成真实系统迁移、外部写入隔离或远程 Updater 自替换。
