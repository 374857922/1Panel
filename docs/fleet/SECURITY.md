# 1Panel Fleet security model and threat assessment

## Security objectives

1. Only an explicitly approved Agent may be controlled by a Core installation.
2. A browser user cannot choose an arbitrary upstream URL or bypass node-level authorization.
3. Credentials and private keys are never exposed in API responses, logs, or ordinary task output.
4. A revoked node or certificate loses access promptly.
5. Remote operations are attributable to a user, a node, and an operation.
6. Loss of network connectivity fails closed for remote operations without affecting local Agent operations.

## Threats and controls

| Threat | Required control | Verification |
|---|---|---|
| SSRF via node endpoint | Accept validated private/overlay IP origins only; no browser-supplied URL; no redirects | Endpoint parser tests; route fuzzing; redirect test |
| DNS rebinding | First MVP rejects hostnames and stores canonical IP literals | Hostname and alternate-IP tests |
| Fake Agent / MITM | Mutual TLS, private CA, node-specific URI SAN and IP SAN validation | Wrong CA, wrong node, expired certificate tests |
| Fake Core | Agent requires a client certificate signed by its paired CA and exact control-plane URI identity | Wrong client cert and wrong control-plane ID tests |
| Enrollment-token theft | 256-bit random token, short expiry, one-time atomic consume, hash-only persistence | Replay, expiry, concurrent-consume tests |
| Token brute force | Rate limit by source and invitation; generic error responses | Rate-limit integration tests |
| Certificate replay/revocation | Expiry, serial tracking, revocation check, rotation | Revoked serial and expired cert tests |
| Header spoofing | Strip internal headers from browser input; Core injects identity after authorization | Spoof `X-Panel-User`, `Proxy-Id`, `CurrentNode`, `X-Forwarded-*` tests |
| Cross-node privilege escalation | Node-scoped RBAC before proxying; default deny | User A cannot access node B tests |
| Dangerous batch execution | Typed operations, explicit permissions, confirmation, bounded concurrency | Permission and partial-failure tests |
| WebSocket hijack | Origin validation, short-lived single-use session ticket bound to user and node | Origin, expiry, replay, cross-node tests |
| Secret leakage | Redaction, hash-only token storage, protected key files, no secrets in audit payload | Log and API snapshot tests |
| Agent compromise | Per-node credentials and least-privilege identity; revoke one node without rotating all nodes | Compromised-node isolation test |
| Network partition | Fail closed, mark stale/offline, no automatic destructive retries | Chaos tests |

## Mandatory implementation rules

- Never set `InsecureSkipVerify: true` in Fleet code.
- Never use `ssh.InsecureIgnoreHostKey()` for Fleet identity verification.
- Never store plaintext enrollment tokens or private keys in the Core database.
- Never accept an Agent base URL from a normal browser API request.
- Never trust `CurrentNode`, `Proxy-Id`, `X-Panel-User`, or forwarding headers without Core-side resolution and authorization.
- Never proxy internal enrollment, certificate, heartbeat, or control-plane endpoints through the generic Agent proxy.
- Never follow redirects from Agent endpoints automatically.
- Never retry non-idempotent destructive operations without reconciliation.
- Never return a certificate private key or CA key through an API.
- Keep Agent management listeners bound to a configured private interface; public exposure must be an explicit, separately reviewed deployment mode.

## Key custody

- Core CA private key: local protected file, owner-only permissions, encrypted backup procedure, no logging.
- Core client certificate: a distinct certificate/keypair per managed node, protected on Core and rotated independently; never distribute its private key to the Agent.
- Agent private key: generated locally and never uploaded; owner-only permissions.
- Agent certificate: public certificate plus local private key; certificate serial tracked by Core.
- Enrollment token: display once, hash before persistence, short TTL, one-time use.

## Fail-closed behavior

- Missing or invalid certificate: reject.
- Unknown node ID: reject; never fall back to local.
- Disabled or revoked node: reject.
- Certificate identity does not match registry node: reject and audit.
- Registry endpoint fails validation: reject and require administrator correction.
- Core CA unavailable: no new enrollments or certificate issuance.
- Node is offline: read/write proxy returns a clear unavailable error; do not silently redirect to another node.

## Security release gates

No P0 release until the tests in this document and `TEST_PLAN.md` pass, the CA recovery procedure is tested, and no unresolved critical/high findings remain in the Fleet code path.
