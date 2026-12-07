# 1Panel Fleet v0.1.2-fleet-beta.4 旧版迁移候选版

Linux AMD64 + ARM64 通用签名预发布包。专门增加旧版无 Updater 环境的冷迁移入口、配置/证书冷快照、事务恢复和 Web 升级进度。**CI 通过不是实际 v2.5.1 dev 或混合集群验收。生产升级必须先验证同源隔离克隆和完整可恢复备份。**

## 旧 dev / 无 Updater：不要执行 install-standalone.sh

1. 在可信 Tag 源码取得 scripts/fleet-agent/verify-offline.py；从此 Release 下载 tar.gz、sha256、fleet-release.json、fleet-release.pub。公钥应与独立已持有的 beta.3/4 信任锚一致（原始 32 字节 SHA256 e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391）。独立核对发布资产摘要。
2. 在 root 私有目录内校验并暂存。下面的 ARCHIVE 和 SHA 必须填真实值，不要复用旧版摘要：

    umask 077
    cd /root/fleet-migration-kit
    read -r -p '发布 tar.gz 文件名: ' ARCHIVE
    read -r -p '独立核对的 SHA256: ' SHA
    case "$(uname -m)" in x86_64) ARCH=amd64;; aarch64) ARCH=arm64;; *) exit 1;; esac
    printf '%s  %s\n' "$SHA" "$ARCHIVE" | sha256sum -c -
    sha256sum fleet-release.pub
    python3 verify-offline.py "$ARCHIVE" --sha256 "$SHA" --arch "$ARCH" --stage "$PWD/verified"
    install -d -m 700 "$PWD/trust-cache"
    ./verified/fleet-updater-linux-"$ARCH" -cache "$PWD/trust-cache" -pubkey-file "$PWD/fleet-release.pub" -manifest "$PWD/fleet-release.json" -archive "$PWD/$ARCHIVE" import

3. 先运行只读检查与签名预检：

    python3 verified/migrate-legacy.py --doctor
    install -d -m 700 /root/fleet-plan
    python3 verified/migrate-legacy.py --work /root/fleet-plan --archive "$PWD/$ARCHIVE" --manifest "$PWD/fleet-release.json" --public-key "$PWD/fleet-release.pub" --sha256 "$SHA"

4. 同源隔离克隆先验证计划、数据一致性、登录、原有节点身份和 mTLS；保留完整恢复点。克隆执行使用新空目录、同样参数和 --apply --review /root/fleet-plan/plan.json --clone-rehearsal --confirm-full-backup --confirm-writers-isolated。生产仅在克隆验收后改为 --confirm-clone-tested，维护窗口内隔离全部外部写入者。不能跳过确认，不支持零停机。见 docs/fleet/BETA4_DEPLOY_ZH.md 第 10 节。

## 已部署 v0.1.1-fleet-beta.4

先升级独立 Updater generation，再通过其 root 本地提交路径升级原生组件。旧 Core 的兼容规则不会自动认识新目标，禁止假装旧版已支持 Web 一键升级。参考前一版 Release 的独立 Updater 自替换步骤，改为本版签名包与真实旧 generation。先分发并演练一台节点，其他节点随后，Core 最后。更早的 beta 按已审核边逐级升级。

## 限制

只支持标准 systemd 原生布局；配置恢复不删除未知新文件，不自动覆盖变更的链接。中断后使用 --status / --recover restart|rollback|provision 按事务阶段恢复。独立 CA CLI、远程部署二进制更新和真实 dev/混合集群兼容性仍须验收。不得将此候选版描述为已认证生产无损升级。
