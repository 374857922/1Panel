# Fleet architecture

## Scope

Fleet is a community-build, Linux-only control plane for multiple 1Panel installations. It keeps the existing 1Panel Core and local Agent model. Core is the administrator-facing control plane; each target host runs a small Fleet Agent beside its existing 1Panel Agent.

Fleet does not replace the target's 1Panel Core or expose a generic remote shell. The first native management slice reuses the existing Agent HTTP API over a dedicated authenticated channel.

## Components

### Core

- **Registry**: GORM-backed records for nodes, invitations, issued certificates, health snapshots and operation audit records.
- **CA**: a dedicated root CA stored in a protected directory. Each node has a unique Agent certificate and a unique Core client certificate.
- **Admin API**: invitation issuance, CSR consumption, approval, certificate issue, pairing export, probe, disable, enable, revoke, metadata and audit endpoints.
- **Core router integration**: community `commonGroups()` includes `FleetRouter`; `POST /api/v2/core/nodes/list` supplies the existing node selector.
- **Native API provider**: the community `MultiNodeProvider.Proxy` implementation resolves the selected canonical node name, authorizes the interactive super-admin session, validates the registry state and uses the node-pinned mTLS transport.

### Fleet Agent

- Linux standalone binary with an explicitly configured private IP/port listener.
- TLS 1.3 mutual authentication, pinned Core identity and node-specific identity.
- Health endpoint and resource snapshot.
- Optional `-panel-proxy`: bridges a fixed allowlist of existing Agent API routes to `/etc/1panel/agent.sock`.
- Optional `-docker`: enables a typed Docker Engine list/start/stop/restart API using only `/var/run/docker.sock`.

The local 1Panel Agent must already be installed and running before the Fleet Agent is started with `-panel-proxy`.

## Enrollment sequence

1. Target runs `fleet-agent init` (or the bootstrap script). The private key is generated and remains on the target. The CLI emits a CSR and CSR fingerprint.
2. Core issues a short-lived one-time invitation for a unique node name and an explicit private endpoint.
3. Target CSR is submitted with the invitation token.
4. Administrator compares the CSR fingerprint through an independent trusted channel and approves the node.
5. Core issues a node-specific Agent certificate and a node-specific Core client certificate.
6. Core exports a pairing JSON containing the CA certificate, CA SHA-256 fingerprint, endpoint and public certificates. It contains no private key.
7. Target imports the pairing with the independently copied CA fingerprint. The CLI verifies the CA, node identity, endpoint and Agent private-key match.
8. Target starts the hardened systemd service.

## Native API request path

1. The existing 1Panel frontend sends its normal request with the `CurrentNode` header.
2. Core's proxy middleware classifies the request as Agent-bound. Core-only routes remain local.
3. The community Fleet provider requires an interactive super-admin session; API-key and MCP authentication are denied for remote Fleet access.
4. Core resolves the canonical node name in the registry and requires the node to be approved and enabled.
5. Core loads the CA and node-specific client credential, validates the stored Agent certificate and creates a node-pinned mTLS client.
6. The shared allowlist validates the method, path, query and absence of WebSocket upgrades.
7. Core streams the request to the exact approved endpoint. The Agent verifies the Core certificate and node binding.
8. Agent applies the same path allowlist and forwards the request over the fixed local Agent Unix socket.
9. The response is streamed back. Only selected response headers, including the operation-resolution header, are copied.

The Core removes the `operateNode` routing query parameter before forwarding. Browser cookies, Authorization/API tokens and CSRF tokens are not forwarded. Core-generated `X-Forwarded-For`, `X-Forwarded-Host` and `X-Forwarded-Proto` metadata is forwarded; client-supplied values are overwritten.

## Native API allowlist

Initial route prefixes:

- `/api/v2/files`
- `/api/v2/containers`
- `/api/v2/hosts`
- `/api/v2/websites`
- `/api/v2/databases`
- `/api/v2/cronjobs`
- `/api/v2/toolbox`
- `/api/v2/apps`
- `/api/v2/settings`
- `/api/v2/backup` and `/api/v2/backups`
- `/api/v2/commands`
- `/api/v2/groups`
- `/api/v2/script`
- `/api/v2/logs`

Core, authentication, internal, MCP and xpack routes are excluded. Host/container terminal and exec/console routes, and all WebSocket upgrades, are excluded. The allowlist is intentionally maintained in code and tested; it is not a user-configurable proxy destination.

## Node selector

The Core endpoint `POST /api/v2/core/nodes/list` returns a local pseudo-node plus approved Fleet nodes. A remote node is marked selectable only if its last accepted health snapshot reports online connectivity and the `panel-proxy` capability. The existing selector fetches the remote Agent settings before switching and checks the remote 1Panel version against Core. If the selected node disappears, loses capability or becomes unhealthy at refresh, the selector returns to local.

The Fleet management page remains separate from the native node selector. It handles enrollment, approval, certificate issue, pairing export, probes, optional Docker lifecycle and operation history.

## Docker operation lifecycle

The optional direct Docker API accepts only a full 64-character container ID and one of `start`, `stop`, or `restart`. Core writes an operation intent before dispatch. Confirmed responses are recorded as `confirmed`; transport or persistence uncertainty is recorded as `unknown`. No operation is automatically retried. This direct API is narrower than the native container-management UI.

## Important boundaries

- Core-only settings, users, authentication and enterprise/xpack APIs remain local or unsupported.
- Terminal/WebSocket is not bridged.
- Disabling or revoking a node blocks new Core-originated requests. A request already accepted by the Agent may complete.
- No automatic CRL, push revocation, certificate rotation or coordinated multi-node deployment exists yet.
- The current CI two-node test uses two listeners on one runner. Separate physical hosts and real network paths still require manual validation.
