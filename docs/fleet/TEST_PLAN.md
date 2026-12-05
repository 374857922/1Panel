# 1Panel Fleet test plan

## Test levels

### Unit tests

- Endpoint parser: valid RFC1918, IPv6 ULA, and approved overlay ranges; reject public, loopback, link-local, multicast, unspecified, hostname, invalid port, URL credentials, path, query, fragment, and zone identifiers.
- Enrollment token: generation entropy/length, canonical encoding, hash consistency, malformed values, mismatch rejection, constant-time comparison path.
- CSR validation: signature, key type/size, SAN allowlist, malformed PEM, oversized input.
- Certificate verification: CA chain, EKU, URI SAN, IP SAN, expiry, not-yet-valid, revocation, wrong control-plane ID, wrong node ID.
- Node state transitions: pending → approved → healthy/stale/offline; disable/revoke/remove transitions.
- Authorization: user permissions per node and operation type.

### Integration tests

- Invitation create → consume → pending node → approve → certificate issuance.
- Concurrent token consumption: exactly one request succeeds.
- Core-to-Agent mTLS health probe and read-only Agent API request.
- Local Agent Unix-socket route remains unchanged.
- Remote Agent route selects only the registry endpoint for the requested node ID.
- Revocation blocks the next connection and active connection policy is documented/tested.
- Agent/Core restart and certificate renewal.
- Streaming file upload/download and WebSocket terminal session after those features are enabled.

### Security tests

- SSRF and endpoint validation bypass attempts.
- Browser-supplied `CurrentNode`, `operateNode`, `Proxy-Id`, `X-Panel-User`, `Host`, and `X-Forwarded-*` spoofing.
- Redirect to loopback, public IP, metadata IP, or another registered node.
- Enrollment replay, expiry, brute force, race, and token leakage in logs.
- Certificate substitution, wrong SAN, wrong EKU, expired/revoked cert, untrusted CA.
- CSRF, RBAC bypass, node-ID enumeration, IDOR, and WebSocket origin/session replay.
- Path traversal and oversized request/response bodies for file APIs.

### Reliability and performance

- Two-node functional baseline.
- 10/50/100 node registry and heartbeat tests.
- Bounded concurrent fan-out and per-node backpressure.
- Agent unavailable, slow, packet loss, latency, route change, Core restart, and Agent restart.
- Ensure one failed node does not block unrelated nodes.
- Verify retry policy never duplicates non-idempotent operations.

## Initial automated checks

- `cd core && go test ./...`
- `cd agent && go test ./...`
- `cd frontend && npm run type-check`
- `cd frontend && npm run build:test`
- `gofmt` and static analysis for changed Go files.

The repository currently declares Go `1.27.3` in both Go modules. CI and local development must use a compatible Go toolchain; older Go installations are not a valid full-project build environment.

## First implementation slice test result

The standalone Fleet utility tests for endpoint validation, enrollment-token handling, CA creation/loading, Agent CSR generation, node certificate issuance, and certificate identity verification were run with Go 1.23.2 using only the standard library. `go test -race -count=1 ./...` and `go vet ./...` passed in the isolated utility module. This is not a full Core/Agent build or an end-to-end mTLS integration test of the whole 1Panel repository.

## Persistent registry tests

The focused Fleet CI now includes the registry subpackage and runs race-enabled tests and vet. New tests cover idempotent schema creation, token digest storage and redaction, canonical endpoints, CSR validation, expiry boundary, revoked invitations, replay, sixteen concurrent consume attempts, rollback after duplicate endpoint, fingerprint mismatch, terminal node revocation, and bounded cursor listing. These tests use a real temporary SQLite database with one pooled connection. Multi-connection contention and full application migration/bootstrap still require separate integration tests. Check the Actions run for actual results.
