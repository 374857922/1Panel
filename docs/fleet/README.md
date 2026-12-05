# 1Panel Fleet

1Panel Fleet is a community-oriented multi-server management extension built on top of the 1Panel `dev-v2` codebase. It aims to let one control plane manage multiple 1Panel Agents while retaining the existing 1Panel operations UI and agent capabilities.

> Status: certificate primitives, persistent enrollment registry, Linux CA storage and isolated mTLS transport implemented. Transport is not wired into Core/Agent startup or management routes; administrator-assisted management routes are available on Linux community Core; no anonymous Agent enrollment or remote operation UI is enabled.

## Product goals

- One control plane for multiple Linux servers.
- Reuse existing Agent APIs for Docker, Compose, files, websites, databases, firewall, monitoring, and system operations.
- Keep the Agent lightweight: managed nodes do not need a separate full Web panel.
- Support private-network deployments first, including ZeroTier overlays.
- Make secure-by-default behavior non-negotiable: mutual TLS, explicit node identity, RBAC, audit logs, and revocation.
- Keep changes isolated from upstream code so upstream `dev-v2` can be merged regularly.

## Non-goals for the first release

- Reimplementing database replication clusters. Existing `cluster_*` services manage MySQL/PostgreSQL/Redis replication and are a separate concern.
- Exposing Agent management APIs directly to the public Internet.
- Arbitrary remote shell execution as the default automation mechanism.
- Windows/macOS Agent support in the first Linux MVP.
- A replacement for Kubernetes or a general-purpose orchestration platform.

## Development baseline

- Upstream: `1Panel-dev/1Panel`
- Upstream branch: `dev-v2`
- Fork: `374857922/1Panel`
- Development branch: `feat/fleet-multi-node`
- Initial upstream base: `34fab0a0ab461c385bd2fac3b46a08e7bd13b07b`
- License inherited from upstream: GPL-3.0; distributed modifications must comply with the license.

## Documents

- [Roadmap](ROADMAP.md)
- [Architecture](ARCHITECTURE.md)
- [Security model](SECURITY.md)
- [API contract](API.md)
- [Test plan](TEST_PLAN.md)

## Current code

`core/utils/fleet` currently provides:

- `ParseAgentEndpoint`: accepts only explicit-port HTTPS endpoints on private/overlay IP addresses; rejects hostnames, public IPs, credentials, paths, query strings, fragments, and unsafe address classes.
- `GenerateEnrollmentToken`: generates a 256-bit URL-safe enrollment secret.
- `HashEnrollmentToken` / `VerifyEnrollmentToken`: validate canonical token encoding and compare token hashes in constant time.
- `NewCertificateAuthority` / `LoadCertificateAuthority`: create and load a P-256 private CA; private-key PEM is explicitly sensitive.
- `GenerateAgentKeyAndCSR`: generate the Agent key locally; only the CSR should be sent to Core.
- `IssueAgentCertificate` / `IssueControlPlaneClientCertificate`: issue node-bound server and per-node Core client certificates using registry-approved identity values.
- `VerifyAgentCertificate` / `VerifyControlPlaneClientCertificate`: verify the CA chain, EKU, node/control-plane URI identity, certificate lifetime, and registered IP SAN.

The internal `core/utils/fleet/registry` package adds SQLite/GORM migrations, name/endpoint-bound invitations, one-time consumption with rollback, CSR validation, pending approval, bounded node listing, and terminal registry revocation. Approval must match a CSR fingerprint verified out-of-band by the administrator. Approval does not issue a certificate or authorize remote access. Revocation does not yet terminate any network connections. Network admission, request limits, audit integration, certificate storage/delivery, and authorization remain required before enabling any endpoints.

## Transport foundation

The Core-side Fleet package includes TLS 1.3 configuration for both peers, per-node certificate identity, mandatory fingerprint authorization callbacks, a destination-pinned HTTP client without environment proxy/redirect/reuse, and per-request Agent authorization. Linux CA storage uses a trusted 0700 directory and atomic no-overwrite 0600 bundle publication. The private key is not encrypted at rest; protect the host and backups. Current transport tests use an isolated HTTPS server and do not activate 1Panel APIs. Existing in-flight requests are not cancelled on revocation. The registry now issues and pins an initial Agent server certificate only after approval, verifies the approved CSR fingerprint again, and denies revoked or expired nodes through a Core-side authorization callback. Agent-side client fingerprint provisioning, certificate delivery, client key persistence, rotation, Agent packaging and integration remain pending.

## Node management

The internal management service adds invitation history, audited administrator-assisted registration, node metadata/grouping, reversible disable/enable, terminal revocation and removal of revoked records. Successful mutations and redacted audit events share a transaction. Removal retains consumed invitations and audit history. Connectivity and lifecycle state are distinct; approved is not online. No remote management port is opened by this service.

## Administrator-mediated enrollment API

Linux community Core registers `/api/v2/core/fleet` under its existing session/password/CSRF middleware. Only the panel super administrator may use it; API keys, local request bypasses, MCP identities and demo mode are denied. Mutations require direct TLS at Core (reverse-proxy forwarded headers are not trusted). The administrator creates an invitation, transfers a locally generated Agent CSR through a trusted channel, consumes the invitation, verifies the CSR fingerprint out of band, and approves the node. Certificate signing is optional until a local Fleet CA is explicitly provisioned. The server certificate is public; no private key is returned.

Provision the CA locally with a stable UUID, trusted parent directory and a 0700 directory owned by the Core service user:

```sh
cd core
go build -o fleet-ca ./cmd/fleet-ca
./fleet-ca -dir /absolute/trusted/fleet -control-plane-id YOUR-UUID init
./fleet-ca -dir /absolute/trusted/fleet -control-plane-id YOUR-UUID check
```

Set `1PANEL_FLEET_CA_DIR` and `1PANEL_FLEET_CONTROL_PLANE_ID` in the Core service environment. Never regenerate a missing CA automatically. Back up the bundle securely. Agent listener, automatic enrollment, client credential provisioning, online health checks and proxying remain unimplemented; lifecycle states are not connectivity states.

The backend CI router test uses temporary embed fixtures for upstream generated Web assets. It does not build or distribute the frontend or a production binary. Full build verification with actual frontend assets remains a release gate.

## Agent bootstrap and read-only listener

The standalone Linux `fleet-agent` command is built from the Core module to reuse the same certificate and endpoint validation code without coupling the upstream Go modules. It is opt-in and does not start or expose the existing privileged Agent. `init` creates a local key and prints only public CSR and fingerprint; `csr` re-exports the existing CSR. `install` accepts public pairing JSON on stdin and requires a separately verified CA DER SHA-256 fingerprint. `serve` binds the exact registered private IP and port and exposes only GET /fleet/v1/health under TLS 1.3, pinned Core client certificate and per-request checks. Keys are kept in exclusive 0600 files in a trusted 0700 directory; no implicit rotation. Core client credentials are stored separately for each node. No automatic enrollment, service installation, arbitrary proxying or production release is implied.

### Manual two-host smoke test (not yet a production install)

Build `go build -o fleet-agent ./cmd/fleet-agent` from `core` for the target Linux architecture. On the Agent, create a trusted 0700 directory, run `fleet-agent -dir /absolute/agent init`, then transfer the CSR to the administrator over a trusted channel. Create/consume an invitation, approve after verifying the CSR fingerprint, issue its certificate, and call `POST /nodes/:id/pairing`. Save only the response `data` object as `pairing.json`. Independently obtain the root certificate DER SHA-256 fingerprint on Core (extract the first certificate from the protected CA bundle with `openssl x509 -in ca.pem -noout -fingerprint -sha256`, remove colons and lowercase). Run `fleet-agent -dir /absolute/agent -ca-fingerprint HASH install < pairing.json`, then `fleet-agent -dir /absolute/agent serve`. Restrict the private listener port at the firewall to the Core address. In the panel session call `POST /nodes/:id/probe` to check authenticated connectivity. This is an explicit administrator-assisted workflow, not unattended enrollment or a full Agent replacement. Client keypair files remain on Core after node removal; preserve/protect them until a deliberate cleanup workflow exists. No arbitrary proxy, terminal, or Docker access is exposed.

## Node connectivity and resource snapshots

Set `1PANEL_FLEET_MONITOR=true` in the Linux community Core service environment to enable periodic authenticated probes after startup. It sweeps approved nodes, at most four concurrently, with a 15-second per-node budget (7-second network probe deadline, remaining time for persistence) and a 30-second pause between sweeps. Manual probes share the same persistence path. The registry exposes last attempt, last successful observation, latest resource snapshot and derived connectivity (online, unreachable, unconfigured, stale, unknown or lifecycle state). A sample older than three minutes is stale; unconfigured credentials are not classified as a network outage. Lifecycle generations reject old probes after disable/re-enable or revocation. CPU is sampled over 200 ms, memory uses available bytes, and disk describes only the root filesystem. Metrics are latest snapshots, not a time-series store. No network-rate or per-mount collection yet. The scheduler is opt-in; no privileged Agent API proxy is enabled.

A network probe deadline records an unreachable observation; cancellation of the parent request or service shutdown does not persist a new observation. Monitor tests cover timeout persistence and skipping disabled nodes.

## First remote management slice: Docker

Run the paired standalone listener with `fleet-agent -dir /absolute/agent -docker serve` to opt into Docker management on that host. Docker socket access is root-equivalent: use only trusted hosts, restrict the listener firewall to Core and protect Core credentials. Without the flag, the listener remains health-only. The implementation uses the fixed local Unix Docker socket and typed list/start/stop/restart operations; no shell, arbitrary reverse proxy, exec, remove, or container creation is exposed. Core requires a real HTTPS administrator session, CSRF for mutation, registered node UUID, current credential pin, and durable operation intent. A 204/valid 304 from Docker confirms the engine accepted/completed that operation; application readiness is not guaranteed. On timeout, network loss or persistence error the result is unknown, never automatically retried. Refresh container state and inspect the operation record before manually retrying. A request in flight at revocation may still execute; credential rotation and Agent-side revocation delivery remain pending. Existing native 1Panel pages are not redirected to the Fleet listener. This is a deliberately separate first operational slice.

The first UI is under System > Fleet management (/hosts/fleet). It uses explicit node UUIDs and local Core session routing; selecting a node never changes the global native panel node, and all remote actions require explicit confirmation. It provides administrator-assisted invitation/CSR enrollment, approval, certificate issue/pairing export, connectivity, container list, start/stop/restart and operation history. This initial page has Chinese UI text, with Chinese/English sidebar titles. Full localization and native page integration are future work. CI now also attempts the real frontend type check and production asset build.

The CI suite includes two independent authenticated Fleet listeners with isolated test Docker backends, exercised through the Core admin HTTP API, and a separate opt-in real Docker lifecycle test on a disposable CI container. The two-listener test uses separate ports on the CI private network interface; it does not claim cross-country physical-server validation. CI status must be checked before installation.

Container stop and restart preserve the Docker-configured graceful shutdown timeout. The remote request has a bounded execution window; operations taking longer than that are recorded as unknown and never retried automatically. Do not interpret an unknown outcome as a definite failure.

CI builds the actual frontend before running the full type check because Vite generates auto-import declarations. The first clean-checkout type-check attempt failed on existing missing auto-import symbols and other upstream file diagnostics. Build and full type-check remain required gates; no errors are ignored. The pinned HTTP transport allows a longer response-header window for graceful Docker operations; health probes retain their shorter caller deadlines.



## Native Agent API bridge

The Fleet Agent can optionally expose the existing local 1Panel Agent API over the paired mTLS channel. This is an allowlisted bridge, not a generic reverse proxy.

Enable explicitly on a server that already runs 1Panel and its local Agent:

```bash
fleet-agent -dir /opt/fleet-agent -panel-proxy serve
```

The bridge connects to the fixed `/etc/1panel/agent.sock` Unix socket. It does not read `DOCKER_HOST`, environment proxy variables, caller-provided hosts, or arbitrary socket paths.

Initial API prefixes: files, containers, hosts, websites, databases, cronjobs, toolbox, apps, settings, backup and logs. Core, auth, internal, MCP, xpack and terminal/WebSocket routes are excluded. Request forwarding uses an explicit header allowlist; browser cookies, Authorization, API tokens, CSRF tokens, CurrentNode, Origin and X-Forwarded headers are never forwarded. Remote node access is restricted to the interactive super-admin session.

The existing Core node selector can now enumerate Fleet nodes through `POST /api/v2/core/nodes/list`. A node becomes selectable only after an approved certificate, a successful recent health probe and the `panel-proxy` capability. The remote 1Panel version is read from its Agent settings API before switching; mismatched versions are rejected.

Large uploads/downloads are streamed, with a 4 GiB request-body ceiling and no automatic retries. WebSockets, terminal sessions, remote Core database/settings APIs, enterprise-only operations and arbitrary shell execution are not bridged. Review this allowlist whenever upstream Agent routes change.

The Core-side streaming transport allows up to ten minutes for a response header after request upload, while the Agent listener uses bounded 30-minute read/write windows for large file transfers and long-running native API actions. Browser request cancellation still propagates through the request context.

The Agent refuses WebSocket upgrade requests at the native API bridge. Container/host terminal and exec routes are explicitly excluded until a separately authenticated, revocable WebSocket transport is implemented. The optional panel-proxy flag fails startup if the fixed local Agent Unix socket is missing; start Fleet Agent after the 1Panel Agent service. The initial route allowlist also covers backups, commands, groups and scripts.

Pairing export includes the SHA-256 fingerprint of the Fleet root CA. The administrator UI displays this fingerprint; copy it independently to the target server and pass it to the installer. Do not copy the fingerprint solely from the pairing JSON itself. The bootstrap script keeps the Agent private key on the target, emits a CSR for approval, and the install script verifies the exported pairing against the independently supplied CA fingerprint before enabling the systemd service.

## Target-server installation

Build the Linux Agent binary for the target architecture, transfer it and the deployment scripts over a trusted channel, then on the target server:

```sh
sudo ./scripts/fleet-agent/bootstrap.sh ./fleet-agent
```

The command creates a protected identity directory and prints JSON containing the CSR. Paste the `csr` value into the Fleet enrollment form. Keep the private key on this server; never upload `agent-identity.json`.

After approving the CSR and exporting the pairing JSON from Core, copy that file to the target server. Copy the CA SHA-256 fingerprint shown separately in the Core UI, then run:

```sh
sudo ./scripts/fleet-agent/install.sh ./fleet-pairing.json VERIFIED_CA_SHA256_HEX
```

The installer refuses to replace an existing pairing, verifies the imported CA fingerprint and Agent private-key match, then installs and enables a hardened systemd unit. The default service enables only the allowlisted native Agent API bridge. For the separate Fleet Docker lifecycle panel, only on hosts with Docker installed, run `sudo ./scripts/fleet-agent/enable-docker.sh`; this grants the Agent access to the root-equivalent Docker socket.

The Agent listens only on the private IP and port embedded in the approved enrollment endpoint. Open that port only between the Core and the node on the private/overlay network. Do not expose the listener to the public Internet. The systemd service runs as root to access the existing 1Panel Agent Unix socket, but drops Linux capabilities and applies systemd filesystem, syscall-family and privilege restrictions. Review the service unit against your host's systemd version before production rollout.
