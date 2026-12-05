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
- Optional direct Docker lifecycle endpoints: list, start, stop and restart with durable operation records and explicit unconfirmed outcomes.
- Node administration UI: display-name/group/remark editing, batch health probing, disable/enable/revoke, and permanent cleanup of revoked records.
- Target-side deployment scripts: local identity bootstrap, CA-pinned pairing import, hardened systemd unit, and optional Docker-socket enablement.

The native bridge is intentionally an allowlisted Agent API proxy, not a generic URL/host proxy. Browser cookies, Authorization/API tokens, CSRF tokens and client-supplied forwarding metadata are not forwarded. Core creates forwarding metadata from the inbound connection. The Core requires a direct TLS connection, validates the interactive super-admin session and CSRF state before routing remote native API requests. If TLS is terminated by a reverse proxy, re-encrypt the upstream connection to Core; untrusted forwarded-proto headers do not satisfy the TLS check.

## Deliberate limitations

- Linux community build only. Windows/macOS Agents and enterprise/xpack modules are not supported by this MVP.
- Terminal and WebSocket upgrades, container exec/console, public-share access, MCP/API-key remote access, and remote Core-only APIs (user management, Core database/settings, authentication) are excluded.
- No automatic certificate rotation, CRL distribution, Agent-side dynamic revocation push, or cancellation of already-running requests after revocation. Core rejects new requests after a node is disabled/revoked; an operation already accepted by the remote Agent may finish.
- No file-transfer resume/checksum protocol or time-series metrics database yet.
- No automatic firewall editing. Open the Agent listener only from the Core address on a private/overlay network.
- The direct Fleet Docker API is narrower than the native container UI. The native 1Panel container page is the preferred interface.
- No production-grade multi-node backup/restore orchestration or coordinated bulk deployment yet.

Do not expose the Agent listener to the public Internet. The Fleet Agent runs as root to access the existing privileged Agent socket; its systemd unit drops Linux capabilities and applies filesystem and process hardening, but this does not make the privileged bridge low-risk. Use it only for trusted administrators on a controlled network.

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
