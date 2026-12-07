# 1Panel Fleet v0.1.3-fleet-beta.4 InstallDir 权限兼容候选版

基于 v0.1.2，增加受信任的本地管理员拥有安装盘根目录时的兼容路径。仍须完整签名验证、同源隔离克隆验收、可恢复备份与业务写入隔离。不是生产无损升级认证。

## /mydata 归 ubuntu 所有

无需更改数据盘所有权。先执行：

    stat -c '%u %U %a %n' /mydata /mydata/1panel /mydata/1panel/db
    id -u ubuntu

仅当 ubuntu 为完全可信、已经具有等价 root 管理权限的本机管理员时，在 root 私有的可信源码或验签暂存目录执行：

    sudo python3 migrate-legacy.py --doctor --trusted-base-owner "$(id -u ubuntu)"

后续计划、克隆演练、生产 apply 和 recover 使用相同参数。只允许 InstallDir 自身归指定 UID 所有；其他祖先以及受检的 1panel 子目录、DB 与 sidecar 仍须 root 所有且非组/其他用户可写。拒绝符号链接、硬链接、目录身份变化。UID 写入本地 root 管理的 Updater 配置。不会 chown/chmod 安装盘。不可用于隔离恶意的目录所有者；该所有者仍能改名子目录。

下载本版四项签名资产，使用原有信任锚校验，获取可信脚本并按 [旧版迁移步骤](BETA4_FIX2_RELEASE_ZH.md) 操作，替换为本版归档、清单和真实摘要，追加上述 UID 参数。完整操作见 BETA4_DEPLOY_ZH.md 第 10 节。禁止用 install-standalone.sh 覆盖旧服务。

已部署 v0.1.2 的节点需先受控升级独立 Updater generation，再执行本地原生组件升级。旧 Core 的兼容规则不会自动认识本版。真实生产迁移及混合集群仍须现场验收。
