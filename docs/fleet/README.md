# 1Panel Fleet

1Panel Fleet is a Linux community-build extension for managing multiple 1Panel installations from one Core panel. It reuses the existing 1Panel Agent API where possible; it is not a separate container-only dashboard.

> **Development status (2026-12-05): active development, not production-certified.** The enrollment, mTLS transport, health probing, native Agent API bridge, existing node selector integration, optional Docker lifecycle API, and target-side systemd installer are implemented on `feat/fleet-multi-node`. CI is still being exercised. No real multi-region production deployment or external security assessment has been completed.

## What works now

- Administrator-mediated enrollment: one-time invitation, target-generated CSR, fingerprint approval, per-node certificate issuance and pairing export.
- Private-network mTLS: TLS 1.3, node-bound server/client certificates, pinned Core identity, explicit endpoint validation, and per-request registry authorization.
- Health and resource snapshots: last probe, latency, CPU/memory/root-disk snapshots, stale/online/unreachable states, bounded-concurrency batch probing, and optional periodic probes.
- Existing 1Panel node selector: Fleet nodes are returned by `POST /api/v2/core/nodes/list`. A node is selectable only when approved, recently healthy, and advertising `panel-proxy`. The selector checks the remote 1Panel version before switching and returns to local when the selected node is no longer eligible.
- Native Agent API bridge: selecting a Fleet node routes supported existing 1Panel pages through the Core's mTLS connection to that node's fixed local Agent Unix socket. Initial route groups include files, containers, hosts, websites, databases, cronjobs, toolbox, apps, settings, backups, commands, groups, scripts and logs.
- Streaming file/API traffic: request and response bodies are streamed; request bodies are capped at 4 GiB. No automatic retries are made for operations with uncertain outcomes.
- Native terminal WebSocket: supported terminal routes use the verified administrator session and terminal lease revalidation.
- Historical metrics: stored samples and node charts for CPU, memory and disk.
- Cross-node file transfer: Core streams the file between nodes and verifies the SHA-256 digest.
- Signed Fleet Agent rolling upgrade: upgrade one node at a time, verify its reported version before continuing, and stop on failure.
- Optional direct Docker lifecycle endpoints: list, start, stop and restart with durable operation records and explicit unconfirmed outcomes.
- Node administration UI: display-name/group/remark editing, batch health probing, disable/enable/revoke, certificate expiry inventory and manual rotation, and newest-first audit history.
- Target-side deployment scripts: local identity bootstrap, CA-pinned pairing import, hardened systemd unit, and optional Docker-socket enablement.

The native bridge is intentionally an allowlisted Agent API proxy, not a generic URL/host proxy. Browser cookies, Authorization/API tokens, CSRF tokens and client-supplied forwarding metadata are not forwarded. Core creates forwarding metadata from the inbound connection. Core requires TLS on the inbound connection, validates the interactive super-admin session and CSRF state before routing remote native API requests. If TLS is terminated by a reverse proxy, re-encrypt the upstream connection to Core; untrusted forwarded-proto headers do not satisfy the TLS check.

Native proxy requests share pinned mTLS connections per node, certificate fingerprint and lifecycle generation. Core checks the registry before forwarding. On the next request after one minute, Core reloads the credentials. Certificate expiry or a change in routing identity invalidates the cache sooner.

## Deliberate limitations

- The Fleet routes and remote native proxy are compiled only with `linux && !xpack && !enterprise`.
- Remote operations require an interactive super-admin session. API-key and MCP access, public shares, and remote Core-only APIs (user management, Core database/settings, authentication) are excluded.
- Core automatically renews short-lived client certificates. Automatic Agent server certificate renewal, coordinated CA rotation, CRL distribution and centralized revocation propagation are pending. Core rechecks in-flight native requests, Docker management, native batches, both endpoints of file transfers, and signed rolling upgrades every five seconds. A registry denial cancels downstream I/O. Operations whose outcomes cannot be confirmed remain recorded as unknown. The Agent also rechecks long-running requests for local revocation. An operation that has already committed its changes may still finish.
- Background non-overwriting, non-empty file copies support explicit verified resume; overwrite/empty-file recovery and durable Agent staging cleanup remain limited.
- Remote firewall writes are intentionally blocked until safe provider rollback is implemented. Open the Agent listener only from the Core address on a private/overlay network.
- The direct Fleet Docker API is narrower than the native container UI. The native 1Panel container page is the preferred interface.
- Before deleting a public backup account, Core checks for scheduled-job references on approved Fleet nodes. A node that fails to respond successfully blocks deletion. Update the native 1Panel Agent on approved nodes to a version that advertises the strict reference-check response before using this guard. Coordinated multi-node backup and restore are pending.

Do not expose the Agent listener to the public Internet. The Fleet Agent runs as root to access the existing privileged Agent socket; its systemd unit drops Linux capabilities and applies filesystem and process hardening, but this does not make the privileged bridge low-risk. Use it only for trusted administrators on a controlled network.

## Local emergency revocation

On the target host, a local operator can create an empty `core-revoked` file in the protected directory passed to Fleet Agent with `-dir`. Its presence rejects every Core credential for that pairing, including newly renewed credentials. Existing requests receive cancellation on the next five-second check. Remove the marker only after the pairing is safe to use again.

The native proxy opens a node circuit after three consecutive upstream transport failures. Requests return HTTP 503 during the 15-second cooldown. One request tests recovery afterward. Circuit opening and recovery emit Core log events. To receive JSON notifications, set `1PANEL_FLEET_ALERT_WEBHOOK_URL` on Core to a trusted HTTPS endpoint. Events include the node ID, event name and UTC timestamp. Delivery uses a bounded, asynchronous queue and records failures in Core logs.

## Architecture

```text
Browser
  |
  | existing 1Panel session + CurrentNode
  v
Core (1Panel community)
  |  session / CSRF / super-admin checks
  |  node registry + CA + per-node client certificate
  |  destination-pinned mTLS
  v
Fleet Agent on selected private IP:port
  |  fixed API allowlist; no arbitrary destination
  |  mTLS peer pinning and request limits
  v
/etc/1panel/agent.sock
  |
  v
Existing local 1Panel Agent APIs
```

The Fleet Agent does not replace the existing 1Panel Agent. It is a small authenticated listener that can optionally bridge approved API paths to the fixed local Unix socket. The `-panel-proxy` flag is opt-in and fails startup if the socket is missing.

## Build the Linux binaries

From the repository's `core` directory:

```sh
go build -o fleet-ca ./cmd/fleet-ca
go build -o fleet-agent ./cmd/fleet-agent
```

Build for the architecture of each target server (for example, amd64 or arm64). Transfer binaries and scripts through a trusted channel. Verify release checksums before distributing binaries; automated signed release publishing is not yet implemented.

## Configure the Core

Provision the Fleet CA once on the Core host, in a dedicated trusted directory owned by the Core service user:

```sh
./fleet-ca -dir /absolute/trusted/fleet -control-plane-id YOUR-STABLE-UUID init
./fleet-ca -dir /absolute/trusted/fleet -control-plane-id YOUR-STABLE-UUID check
```

Set these environment variables in the Core service:

- `1PANEL_FLEET_CA_DIR`: the protected CA directory.
- `1PANEL_FLEET_CONTROL_PLANE_ID`: the stable UUID used when creating the CA.

Never regenerate a missing CA automatically. Back up its private key securely. To enable periodic probes, optionally set `1PANEL_FLEET_MONITOR=true`; manual probing remains available in the Fleet page.

## Enroll and install a target node

1. On the target 1Panel server, run the bootstrap script as root:

   ```sh
   sudo ./scripts/fleet-agent/bootstrap.sh ./fleet-agent
   ```

   It installs the binary under `/usr/local/sbin`, creates `/etc/1panel/fleet-agent` with mode 0700, and prints JSON containing the CSR. Copy only the `csr` value to the Core Fleet enrollment form. The private key remains on the target; never upload `agent-identity.json`.

2. In **System → Fleet management**, create a ten-minute invitation using a unique node name and the target's private/overlay IP plus an explicit port (for example `https://10.0.0.2:9443`). Transfer the one-time token and CSR through a trusted channel.

3. Compare the displayed CSR fingerprint with the fingerprint produced on the target. Approve only the exact CSR you intended.

4. Issue the node certificate and export the pairing JSON. The Core UI displays the Fleet CA SHA-256 fingerprint separately. Copy that fingerprint independently; do not trust a fingerprint copied only from the pairing JSON.

5. Copy the pairing JSON to the target and install it:

   ```sh
   sudo ./scripts/fleet-agent/install.sh ./fleet-pairing.json VERIFIED_CA_SHA256_HEX
   ```

   The installer verifies the independent CA fingerprint and that the issued Agent certificate matches the target's locally stored private key. It refuses to overwrite an existing pairing, then installs and enables a hardened `fleet-agent.service`.

6. Return to the Core Fleet page and run a connectivity probe. Once the node is approved, healthy and advertises `panel-proxy`, it appears in the existing 1Panel node selector. Selecting it switches supported native pages to that remote server.

The Agent binds only to the exact private IP and port in the approved endpoint. Ensure that IP is assigned to the target host (including a ZeroTier interface when used). Permit inbound traffic on that port only from the Core host over the private/overlay network.

### Optional direct Docker lifecycle panel

The native 1Panel container page works through `-panel-proxy`. If you also want the separate Fleet Docker start/stop/restart panel, and Docker is installed on the target, run:

```sh
sudo ./scripts/fleet-agent/enable-docker.sh
```

This enables access to `/var/run/docker.sock`, which is root-equivalent. Do not enable it unless needed.

## CI and validation

The Fleet workflow checks:

- Fleet security primitives and registry tests with the Go race detector.
- Go vet and Fleet CA/Agent command compilation.
- Shell syntax of the bootstrap/install/service helper scripts.
- A disposable real Docker container lifecycle test.
- Core router authorization, Fleet router registration and migration compilation.
- Actual frontend production build followed by the full TypeScript check.

The two-node integration test uses two independent mTLS Agent listeners and isolated Docker backends on the CI runner. It verifies node-scoped routing, request-header boundaries, disabled-node denial and operation records. It does **not** replace testing on physically separate servers, different network paths, or a production firewall.

## Documentation

- [Roadmap](ROADMAP.md)
- [Architecture](ARCHITECTURE.md)
- [Security model](SECURITY.md)
- [API contract](API.md)
- [Test plan](TEST_PLAN.md)

Development branch: [`feat/fleet-multi-node`](https://github.com/374857922/1Panel/tree/feat/fleet-multi-node). Keep this branch separate from `main` until the full CI suite passes and real-host validation is complete.

## Linux platform compatibility

The target and Core may have different CPU architectures. Linux x86_64 (amd64) and aarch64 (arm64) are the supported build targets; 32-bit ARM, Windows, macOS and non-systemd native installation are not supported. Docker image availability and native 1Panel component compatibility remain workload-specific.

Use `make build_fleet_linux FLEET_ARCH=arm64` or `FLEET_ARCH=amd64` to build the Fleet listener and CA CLI. The bootstrap checks the host and ELF machine before changing an executable; signed upgrades continue to check architecture on both sides. `fleet-agent platform` reports architecture and distribution without initializing credentials. For the Core and native Agent use the original 1Panel build flow with the matching GOARCH and genuine upstream KVM helper assets.

Compatibility CI runs native tests on x86_64 and ARM64 Linux runners, plus container smoke tests on Ubuntu, Debian, Rocky Linux, AlmaLinux, Oracle Linux and openSUSE. Containers do not validate systemd, firewall, network configuration or real host deployment. Network configuration support is determined by the existing native backends (Netplan, NetworkManager, systemd-networkd, ifupdown), not distribution name alone. Use Ubuntu/Debian and RHEL-family VMs for real deployment acceptance before production.

For rolling upgrades in a mixed cluster, select nodes together, then choose the signed ELF for one architecture. The dialog displays each node's reported platform and includes only matching eligible nodes. Use the other architecture's independently signed artifact for the remaining nodes. A compatibility CI archive is unsigned; it is intended for manual initial deployment, not signed rolling upgrades.

### Installation preflight and environment inventory

Run `sh scripts/fleet-agent/preflight.sh ./fleet-agent` using the trusted, checksum-verified local binary before installing. The read-only check reports CPU architecture, distribution, package tools, firewall/network tools, SELinux visibility and required sockets. A missing systemd or native socket is a hard failure; missing optional Docker/firewall/network tools do not imply installation failure. Bootstrap does not install dependencies or change firewall/SELinux policies. On minimal RPM images the installer uses SHA-256 instead of cmp. Node health reports the same advisory tool inventory; older Agents omit it and remain compatible. CentOS Stream 9 and openEuler 24.03 LTS SP4 are added to userspace smoke coverage. Actual native service management and SELinux enforcement still require VM acceptance.

If pairing import succeeded but service startup failed (for example, the overlay IP is not assigned yet, the native Agent socket is absent, or systemd/SELinux rejected startup), inspect `journalctl -u fleet-agent.service`, resolve the underlying problem, and run `sudo sh scripts/fleet-agent/activate.sh`. It verifies the stored pairing and certificate/private-key match without exposing secrets, refuses local revocation and refuses to overwrite a different service unit. It does not regenerate or rotate identity. An active unit is not sufficient to prove mTLS readiness; verify from Core. Anolis OS 23.4 is also in the userspace matrix. The smoke loop now reports each distro result even if an earlier image fails.

See [offline component packaging and dependency installation](OFFLINE.md). The manual workflow builds actual frontend/Core/native Agent/Fleet binaries; requires verified KVM hashes; it does not upload test-only fixtures or claim a complete first-install bundle. The dependency helper supports explicit local APT/DNF/YUM/Zypper installation of missing CLI packages only.

The Fleet Agent rolling updater now verifies live architecture, capabilities and native 1Panel version before dispatch and after restart. It stops a batch if the native version or expected capabilities change, serializes rolling batches in a Core process, and does not rewrite a node already at the requested Fleet version. It does not yet upgrade native Agent/Core binaries or migrate databases. Local cached-image platform checks are read-only. See TEST_PLAN.md for the mixed-host evidence command. `sh scripts/fleet-agent/selinux-diagnose.sh` reports local status and label mismatches without applying policy or exposing audit records to Core.

## 一键安装与接入

从可信发行渠道取得包含签名通用包的 `fleet-install.pyz`。在空白的 Linux systemd 主控运行：

```sh
sudo python3 fleet-install.pyz
```

安装器识别 amd64 或 arm64，校验发行签名，选择可用端口，初始化单机 HTTPS、Fleet CA 和独立 Updater。首次确认后自动执行，结束时显示证书指纹和 `sudo 1pctl user-info`。多网卡或反向代理环境可通过 `--host` 指定浏览器实际访问的 IPv4 地址或 DNS 名称。`--plan` 只验签并显示计划，`--yes` 用于预先确认空白机安装。需要 Python 3、OpenSSL 和 GNU 基础工具。

首次安装中断后，使用同一个安装包重跑。安装器使用 `/var/lib/1panel-fleet-install/install.json` 记录进度。识别到既有安装时先运行迁移检查，已配置 Updater 的主机进入发布中心升级。旧版确认执行仍使用已审核的签名迁移包。将原迁移工具参数放在 `--migrate` 后，入口会传入已验签的包、摘要和公钥。

打开主控「多服务器管理」→「SSH 一键接入」。填入节点私网地址、SSH 凭据和从可信控制台核对的主机指纹。空白子节点从主控当前发行包获取匹配架构的组件，完成配对并配置独立 Updater。现有原生 Agent 可直接配对。主控与子节点都无需访问互联网。

已有单独的通用归档时，将 `fleet-release.json` 和 `fleet-release.pub` 放在同一目录，使用 `sudo python3 fleet-install.pyz --bundle /path/to/bundle.tar.gz`。

## beta.4 中文安装与迁移

- [beta.4 完整部署与迁移手册](BETA4_DEPLOY_ZH.md)：全新主控、子节点、纯内网、早期版本冷迁移及回滚。

- [v0.1.1-fleet-beta.4 修复版发布及安装说明](BETA4_FIX1_RELEASE_ZH.md)：角色隔离修复、全新安装、已部署 beta.4 的受控升级。
