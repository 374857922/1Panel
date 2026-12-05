# 1Panel Fleet API contract (planned)

This document describes the intended API surface. It is not a claim that these endpoints already exist.

## Conventions

- Prefix: `/api/v2/core/fleet`.
- Management requests use the existing Core session authentication, CSRF, and RBAC middleware.
- Agent bootstrap endpoints are separate from ordinary management APIs and have strict rate limits.
- Node identity is a stable UUID. Display names and IP addresses are not identities.
- Browser requests may send a node ID, but never an upstream URL, certificate, private key, or internal proxy identity header.
- Responses never include private keys or plaintext enrollment tokens except the one-time invitation creation response.

## Planned endpoints

| Method | Path | Purpose | Permission |
|---|---|---|---|
| POST | `/enrollments` | Create one-time enrollment invitation | Fleet administrator |
| POST | `/enrollments/consume` | Exchange invitation + CSR for pending enrollment | Agent bootstrap token |
| GET | `/nodes` | List nodes visible to current user | Fleet node read |
| GET | `/nodes/{nodeID}` | Node detail | Fleet node read |
| POST | `/nodes/{nodeID}/approve` | Approve pending node and issue certificate | Fleet administrator |
| PATCH | `/nodes/{nodeID}` | Update name/group/labels/endpoint | Fleet node manage |
| POST | `/nodes/{nodeID}/disable` | Disable node operations | Fleet administrator |
| POST | `/nodes/{nodeID}/certificates/revoke` | Revoke credentials | Fleet administrator |
| DELETE | `/nodes/{nodeID}` | Remove after revocation | Fleet administrator |
| GET | `/nodes/{nodeID}/health` | Read last heartbeat / probe result | Fleet node read |

## Enrollment request

`POST /enrollments` request:

```json
{
  "requestedNodeName": "edge-linux-01",
  "expiresInSeconds": 600
}
```

Response (token is returned once):

```json
{
  "data": {
    "invitationId": "uuid",
    "token": "<one-time-secret>",
    "expiresAt": "RFC3339 timestamp",
    "joinCommand": "1pctl fleet join ..."
  }
}
```

The database stores only the token hash. The response must be marked `Cache-Control: no-store`; the token must be redacted from application and reverse-proxy logs.

## Enrollment consume request

`POST /enrollments/consume` is called by the Agent over validated HTTPS:

```json
{
  "token": "<one-time-secret>",
  "csr": "<PEM CSR>",
  "node": {
    "name": "edge-linux-01",
    "agentVersion": "...",
    "os": "linux",
    "arch": "amd64"
  }
}
```

The server validates token format/hash/expiry/unused state, CSR signature, public-key algorithm and size, requested SAN constraints, metadata length, and source rate limits. It creates a pending record; it does not grant control-plane access before approval.

## Error model

Use existing Core response envelopes where compatible. Fleet-specific error codes should be stable and non-sensitive:

- `FLEET_INVALID_ENDPOINT`
- `FLEET_INVITATION_INVALID`
- `FLEET_INVITATION_EXPIRED`
- `FLEET_INVITATION_CONSUMED`
- `FLEET_NODE_NOT_FOUND`
- `FLEET_NODE_PENDING_APPROVAL`
- `FLEET_NODE_DISABLED`
- `FLEET_NODE_REVOKED`
- `FLEET_CERTIFICATE_INVALID`
- `FLEET_NODE_UNAVAILABLE`
- `FLEET_PERMISSION_DENIED`

Do not reveal whether a token hash exists, whether a node name exists, or detailed certificate parsing failures to unauthenticated callers.

## Remote Agent proxy

Existing Agent operation paths remain unchanged. Core selects the target node from the authenticated request, resolves its registered endpoint, checks node-scoped authorization, and proxies the request over mTLS. Internal Fleet bootstrap/heartbeat/certificate routes are not eligible for generic proxying.

## Registry implementation notes (2026-12-05)

The internal store now requires the administrator to select the canonical private HTTPS endpoint and node name when issuing an invitation; enrollment cannot override them. The upcoming approval API must require the expected CSR SHA-256 fingerprint and authenticated operator identity. The fingerprint must be obtained through a trusted out-of-band channel, not merely copied from the pending node displayed by Core. Invitation TTL is limited to 60–900 seconds. None of the planned network endpoints are registered yet. Do not expose the store directly; authorization, rate limits, generic error responses, and audit policy are mandatory at the HTTP boundary.

## Implemented administrator API (Linux community)

All paths below are relative to /api/v2/core/fleet. Session super-admin only, CSRF for mutations, direct Core HTTPS for mutations; no bearer-token or anonymous endpoint is enabled.

| Method | Path | Purpose |
| --- | --- | --- |
| POST | /enrollments | name, endpoint, expiresInSeconds (60–900) |
| GET | /enrollments | after, limit; redacted history |
| POST | /enrollments/consume | token and CSR PEM string; administrator-mediated |
| POST | /enrollments/:id/revoke | revoke unused invitation |
| GET | /nodes | after, limit, state, group |
| GET | /nodes/:id | node detail |
| POST | /nodes/:id/approve | fingerprint (out-of-band verified CSR digest) |
| PATCH | /nodes/:id | displayName, group, remark (full metadata replacement) |
| POST | /nodes/:id/disable | approved to disabled |
| POST | /nodes/:id/enable | disabled to approved |
| POST | /nodes/:id/revoke | terminal revocation |
| DELETE | /nodes/:id | remove revoked node only |
| POST | /nodes/:id/certificate | issue initial 90-day Agent certificate from configured CA |
| GET | /nodes/:id/certificate | export approved, valid public certificate and CA |
| GET | /audit | after (numeric audit ID), limit |

Responses use code/data or code/message with actual HTTP status. All management responses are no-store. Successful writes and audit records commit atomically. No online state or remote operation is implied by approval. No network enrollment endpoint, renewal, active connection teardown or full UI is available yet.

### Pairing and on-demand connectivity

- `POST /nodes/:id/pairing`: for an approved node with an issued server certificate, creates or loads its dedicated Core client keypair from the configured CA directory. Returns only public pairing JSON in `data`; export that object to the Agent. Independently verify the root SHA-256 fingerprint before import. No rotation or automatic overwrite.
- `POST /nodes/:id/probe`: uses the registered endpoint, stored client key, live registry authorization and pinned Agent certificate to fetch the fixed read-only health endpoint. Returns `health`, `latencyMs`, and `checkedAt` on success; 502 on connection/protocol failure. No persisted online status or scheduling yet.

### Docker management (opt-in)

- GET /nodes/:id/docker/containers: list up to 1000 containers, returning only ID, names, image, state, status.
- POST /nodes/:id/docker/action: JSON {id: full 64-character container ID, action: start|stop|restart}; durable intent before dispatch; response contains operationId and confirmed state, or HTTP 502 for an unconfirmed outcome. No automatic retries.
- GET /nodes/:id/operations: latest operation records (limit 1–100), including actor, node, full container ID, action and result. Started records left by a Core crash are unresolved, not success.

All Fleet admin endpoints now require direct HTTPS, including reads. Remote Docker routes require explicit Agent -docker opt-in.
