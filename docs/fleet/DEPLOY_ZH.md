# 1Panel Fleet 完整离线部署指南（不依赖官方安装脚本）

> beta.4 请优先阅读 [新版完整部署与迁移手册](BETA4_DEPLOY_ZH.md)。下文为历史构建说明，旧版本直接覆盖升级不属于已验证迁移路径。

本离线包内置 `1panel-core`（含优化后的最新前端）、`1panel-agent`、`fleet-agent`、`fleet-ca`、`1panel-core.service`、`1panel-agent.service`、`fleet-agent.service` 以及一键独立安装脚本 `install-standalone.sh`。

- **全新空白 Linux 服务器**：无需联网、无需先装官方原版 1Panel，直接一条命令安装。
- **已有 1Panel v2 服务器**：自动识别并保留原 `/usr/local/bin/1pctl`、数据库与登录信息，平滑替换升级。

---

## 本次构建的完整离线包（已通过 `verify-offline.py` 校验）

| 架构 | 文件路径 | 大小 | SHA-256 |
| --- | --- | --- | --- |
| **`linux/all`（推荐，amd64 + arm64 合体包）** | `dist/1panel-fleet-linux-all-1c0e8af20bed3f57f17533fe4784dfc086a5aec4.tar.gz` | 132 MB | `a5b704f8c1e0a5a158d44a9c92b33da8998ff7c8ce46d46f4ff0003d517c334f` |
| `linux/amd64` | `dist/1panel-fleet-linux-amd64-1c0e8af20bed3f57f17533fe4784dfc086a5aec4.tar.gz` | 129 MB | `880b190fea8bbc4e4ffd09856acbfd05ff11f670148285476abced3e96f5803b` |
| `linux/arm64` | `dist/1panel-fleet-linux-arm64-1c0e8af20bed3f57f17533fe4784dfc086a5aec4.tar.gz` | 124 MB | `488d84af1dedaa4fc3a0cfceac4010a6755a4a028f456bdbd626c7ceefbf9fc2` |

---

## 一、主控端一键安装（Core 节点）

将对应架构的 `.tar.gz` 上传到主控端服务器后执行：

```sh
mkdir -p /tmp/fleet-pkg
tar -xzf 1panel-fleet-linux-amd64-1c0e8af20bed3f57f17533fe4784dfc086a5aec4.tar.gz -C /tmp/fleet-pkg
cd /tmp/fleet-pkg

# 一键安装（全新机自动生成 1pctl/端口/账号密码并初始化 Fleet CA；已有 1Panel 自动保留原数据）
sudo sh ./install-standalone.sh --role core
```

> 可选参数（仅全新安装生效）：`--base-dir /opt`、`--port 18080`、`--username admin`、`--password 你的密码`、`--entrance 入口路径`。
>
> **安装完成后必做**：登录主控端 1Panel → **面板设置 → 安全 → 面板 SSL**，选**自签名证书**开启 HTTPS，随后用 `https://主控IP:端口/入口` 登录即可使用多服务器管理。

---

## 二、被控端一键安装（Target 节点）

将对应架构的 `.tar.gz` 上传到被控端服务器（支持 amd64 / arm64 混合纳管）后执行：

```sh
mkdir -p /tmp/fleet-pkg
tar -xzf 1panel-fleet-linux-arm64-1c0e8af20bed3f57f17533fe4784dfc086a5aec4.tar.gz -C /tmp/fleet-pkg
cd /tmp/fleet-pkg

# 一键安装本地 1panel-agent、fleet-agent 并自动生成 CSR 与指纹
sudo sh ./install-standalone.sh --role agent
```

### 在主控端完成纳管配对
1. 复制被控端输出的 `csr` 值，登录主控端 HTTPS 面板 → **多服务器管理 → 注册服务器**。
2. 填写节点名称与被控端内网/ZeroTier 地址（如 `https://10.0.0.2:9443`）生成邀请并提交 `csr`。
3. 核对 CSR 指纹一致后点击 **批准** → 点开节点 **详情** → 点击 **签发 Agent 证书** → 点击 **导出配对文件** 下载 `fleet-pairing.json`（并记下页面显示的 64 位 CA SHA-256 指纹）。
4. 将 `fleet-pairing.json` 上传到被控端 `/tmp/fleet-pkg/`，执行：
   ```sh
   sudo sh /tmp/fleet-pkg/install.sh /tmp/fleet-pkg/fleet-pairing.json <64位CA_SHA256指纹>
   ```
5. 被控端防火墙仅放行主控端内网/ZeroTier IP 访问监听端口（如 `9443/tcp`），回主控端点击 **探测（Probe）** 即可上线。

---

## 三、常用运维与排障命令

- **查看主控端面板信息**：`sudo 1pctl user-info`
- **启停/重启服务**：`sudo 1pctl start|stop|restart|status`
- **查看日志**：
  - 主控端：`journalctl -u 1panel-core.service -n 100 --no-pager`
  - 原生 Agent：`journalctl -u 1panel-agent.service -n 100 --no-pager`
  - Fleet Agent：`journalctl -u fleet-agent.service -n 100 --no-pager`
- **被控端配对成功但服务未启动时单独激活**：`sudo sh /tmp/fleet-pkg/activate.sh`
- **被控端可选开启 Fleet 独立 Docker 面板**：`sudo sh /tmp/fleet-pkg/enable-docker.sh`
