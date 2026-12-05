# 1Panel Fleet architecture

## 1. Current upstream baseline

The fork is based on upstream `dev-v2` commit `34fab0a0ab461c385bd2fac3b46a08e7bd13b07b`.

Relevant existing building blocks:

- Core and Agent are separate Go modules (`core/go.mod` and `agent/go.mod`).
- Core forwards local Agent API requests through the Unix socket at `/etc/1panel/agent.sock`.
- Core's router middleware already reads `CurrentNode` / `operateNode` and calls `xpack.MultiNodeProvider.Proxy` for Agent-bound routes.
- The frontend already has a node selector and `CurrentNode` request-header handling, but the selector is gated by `isXpackOrEE`.
- Community `MultiNodeProvider` implementations are placeholders: remote proxying and node metadata loading are not implemented.
- Agent's community XPack certificate validator currently returns `true`, and its generic request transport disables TLS verification. These are not acceptable for Fleet transport.

The existing `cluster_*` Agent services implement database replication-cluster operations. They are not the multi-server Fleet registry or control plane and must remain conceptually separate.

## 2. Target architecture

```mermaid
flowchart TB
    UI[Vue 3 Web UI] --> CORE[Core API / Control Plane]
    CORE --> AUTH[Session auth + RBAC + audit]
    CORE --> REG[(Fleet node registry)]
    CORE --> CA[Private CA / certificate lifecycle]
    CORE --> LOCAL[Local Agent via Unix socket]
    CORE --> PROXY[Fleet mTLS proxy]
    PROXY --> A1[Remote Agent A]
    PROXY --> A2[Remote Agent B]
    PROXY --> A3[Remote Agent N]
    A1 --> OS1[Linux / Docker / files / firewall]
    A2 --> OS2[Linux / Docker / files / firewall]
    A3 --> OS3[Linux / Docker / files / firewall]
```

### Core control plane

Responsibilities:

- User authentication, RBAC, node-level authorization, API routing, audit, and task orchestration.
- Fleet node registry and lifecycle.
- Invitation issuance and atomic one-time consumption.
- Private CA, certificate signing, renewal, and revocation.
- Outbound mTLS requests to registered Agent endpoints.
- Health checks, bounded fan-out, task state, and UI aggregation.

Core remains the only public Web entry point. Agent management listeners should bind only to a configured private/overlay interface and must not be exposed publicly by default.

### Agent data plane

Responsibilities:

- Continue to expose existing 1Panel Agent APIs for host operations.
- Add a separate Fleet mTLS listener for authenticated remote control-plane requests.
- Keep node private keys on the managed host.
- Report health and capabilities.
- Enforce that the requesting certificate belongs to the paired control plane.
- Keep local Unix-socket access for the local Core installation.

The first MVP targets Linux Agents. Windows/macOS service packaging and OS-specific operations are later milestones.

## 3. Network model

First release uses a private routed network such as ZeroTier. Core initiates HTTPS requests to Agent private/overlay IPs. Agent management ports are not opened to the public Internet.

Endpoint policy for the first implementation:

- HTTPS only.
- Explicit TCP port required.
- Literal private or approved shared-overlay IP only; no DNS hostnames.
- Reject loopback, unspecified, multicast, and link-local addresses.
- Reject credentials, non-root paths, query strings, and fragments.
- No automatic redirects.
- No arbitrary endpoint supplied in a browser request.

A reverse outbound tunnel for NAT-only nodes may be added later; it is not required for the first two-node milestone.

## 4. Node identity and trust

Every installation has a control-plane ID. Every remote Agent receives a stable UUID node ID. Display name and endpoint are mutable metadata and must never be used as the cryptographic identity.

Certificate identity uses URI SANs:

- Per-node control plane client certificate: `spiffe://<control-plane-id>/control-plane/<control-plane-id>/node/<node-id>`. Each node gets a distinct Core client keypair retained only by Core.
- Agent server certificate: `spiffe://<control-plane-id>/node/<node-id>` plus the registered IP SAN.

Core verifies the Agent certificate chain, serverAuth EKU, URI SAN node ID, IP SAN, expiry, and revocation. Agent verifies the Core certificate chain, clientAuth EKU, and control-plane URI SAN. Certificate serials are tracked for revocation.

Bootstrap flow:

1. An administrator creates an invitation. Core generates a 256-bit random token, stores only its hash, sets a short expiry, and limits it to one successful use.
2. The Agent generates its private key locally and creates a CSR.
3. The Agent connects to the Core's normal HTTPS endpoint, validating the server certificate or a pinned CA/fingerprint for private installations.
4. The Agent submits the invitation token, CSR, and non-secret node metadata.
5. Core validates token hash, expiry, one-time status, rate limits, and CSR constraints, then creates a pending node.
6. An administrator approves the pending node.
7. Core signs a node-specific certificate. Agent stores its private key and certificate with restrictive file permissions.
8. Agent starts its private-interface mTLS listener. Core validates the node identity before allowing API proxying.

Invitation consumption must be atomic. A token must not be reusable if two enrollment requests race. Expired and consumed tokens must be rejected even if their hashes match.

## 5. Persistence model

Proposed Core tables (names are subject to upstream naming conventions):

### `fleet_nodes`

- `id`: stable UUID (primary business identity).
- `name`: display name, unique within a control plane.
- `endpoint`: validated HTTPS origin; no credentials or path.
- `status`: pending, healthy, stale, offline, disabled, revoked.
- `group_id`, `labels`: organization metadata.
- `agent_version`, `panel_version`, `os`, `arch`, `cpu_cores`, `memory_bytes`.
- `last_seen_at`, `last_error`, `created_by`, `approved_by`, timestamps.

### `fleet_enrollment_tokens`

- token hash only; never persist or log the plaintext token.
- expiry, consumed timestamp, creator, optional requested node name, status.
- optional attempt counters and source-IP metadata for rate limiting.

### `fleet_certificates`

- node ID, certificate serial, not-before, not-after, revoked timestamp, reason.
- certificate PEM may be stored as public material; private keys must not be stored in this table.

CA private key is file-backed and permission-restricted, outside normal API responses. Backup and recovery must protect it separately.

## 6. Request routing

The browser supplies a stable node ID, never an upstream URL. Core performs these steps:

1. Authenticate the user and apply existing CSRF, session, and RBAC middleware.
2. Resolve the requested node ID from the Fleet registry.
3. Check the user's permission to operate on that node and the requested operation.
4. Reject pending, disabled, revoked, stale (for operations requiring availability), or untrusted nodes as appropriate.
5. Build the upstream URL only from the validated registry record.
6. Establish mTLS with a node-specific client transport and verify the remote Agent identity.
7. Forward only required headers; strip browser-supplied internal identity, forwarding, and proxy headers.
8. Stream the response and write an audit event with operator, node, API operation, result, and request correlation ID.

The existing local Agent Unix-socket path remains unchanged. Fleet remote routing is added as a separate path; do not make the community XPack placeholder provider responsible for Fleet security.

## 7. API contract (planned)

All management endpoints live under `/api/v2/core/fleet` and use the existing Core session/CSRF/RBAC boundary.

- `POST /enrollments`: issue a one-time invitation (administrator only).
- `POST /enrollments/consume` Agent bootstrap endpoint; token and CSR only, strict rate limit.
- `GET /nodes`: list nodes visible to the current user.
- `GET /nodes/{nodeID}`: node detail and health metadata.
- `POST /nodes/{nodeID}/approve`: approve a pending node.
- `PATCH /nodes/{nodeID}`: update name, group, labels, or endpoint under validation.
- `POST /nodes/{nodeID}/disable`: disable operations without losing audit history.
- `POST /nodes/{nodeID}/certificates/revoke`: revoke node credentials.
- `DELETE /nodes/{nodeID}`: remove a node only after safe revocation and confirmation.
- `GET /nodes/{nodeID}/health`: return last heartbeat and current probe status.

The existing Agent API routes remain the operation API. Core resolves the selected node and proxies only routes already classified as Agent operations. Internal Fleet bootstrap/heartbeat/certificate routes are not eligible for generic proxying.
