# Fleet P0 Security Review

Date: 2026-12-05

Branch: `feat/fleet-multi-node`

This document records the P0 security work and the remaining production blockers. It is an engineering status document, not a security certification.

## Completed in this pass

### Core client certificate lifecycle

- Core client certificates are now issued with a 24-hour lifetime.
- Core renews a certificate when 6 hours or less remain.
- Legacy 90-day Core client certificates are migrated on first use.
- Renewal replaces the existing protected credential file atomically.
- A corrupt file, symlink, mismatched key, wrong CA, wrong control-plane ID, or wrong node identity fails closed. It is never silently overwritten.
- Agent pairing startup validates the stored Core certificate's CA signature and SPIFFE identity even if that historical certificate has expired. Live TLS handshakes still validate the presented certificate against the current time, so an expired certificate cannot authenticate.
- Agent trust is based on the independently pinned Fleet CA and the exact control-plane/node SPIFFE identity, not a leaf fingerprint. This allows a new leaf certificate for the same identity to be accepted without re-pairing.

Core renewal is performed when the Core loads a node client credential for a remote API request or monitoring probe. If Core is offline longer than the certificate lifetime, the first request after restart renews it before opening the remote TLS connection.

### Docker operation audit

- A Docker operation's `started` state and its audit event are committed in one transaction before the remote side effect is dispatched.
- The terminal `confirmed` or `unknown` state and its audit event are committed atomically.
- If the audit insert fails, the operation state change rolls back.
- A timeout or lost response is recorded as `unknown`; the side effect is not retried automatically.

## Important security semantics

### Revocation

The Core registry immediately denies new Core-to-Agent connections for disabled or revoked nodes through the live authorization callback.

This is not yet a complete agent-side revocation system. An already-issued, CA-signed Core client certificate can still be presented directly to an Agent until it expires. The new 24-hour lifetime bounds this exposure window, but does not make revocation instantaneous. A signed short-lived authorization lease or an Agent-enforced revocation feed is still required for immediate revocation of a stolen credential.

In-flight requests are not forcibly cancelled when a node is revoked. Side-effect outcomes that cannot be confirmed must remain `unknown`.

### Agent server certificate renewal

Agent server certificates are still stored in the node credential record and the Agent pairing file. Automatic rotation and a safe two-phase handover are not implemented in this pass. Do not assume the Agent server certificate renews automatically.

### CA backup and recovery

The CA private key remains outside the Fleet database in a protected local file. A complete, tested encrypted backup/restore workflow, recovery validation, and CA rotation workflow remain outstanding. Losing the CA private key currently prevents normal certificate renewal and requires a planned re-enrollment/recovery procedure.

### Audit coverage

Docker operation lifecycle events now enter the unified audit table. The existing native 1Panel API proxy still needs a carefully designed audit layer for mutating requests. It must record actor, node, route/action, request correlation ID, timestamp and outcome without recording request bodies, credentials, passwords, SQL, or uploaded file contents.

## Required rollout

1. Build the Core and the updated `fleet-agent` from the same branch.
2. Upgrade the Agent on each managed Linux node before relying on Core client certificate rotation.
3. Restart `fleet-agent.service` and verify its health endpoint.
4. Trigger a Fleet health probe and a read-only remote API request.
5. Verify the Core client certificate file has a 24-hour validity window and is renewed when the remaining lifetime is below 6 hours.
6. Verify that the Agent starts when the stored Core certificate is expired, then accepts the newly issued CA-signed certificate for the same node identity.
7. Do not test revocation with production credentials until the Agent-side revocation mechanism is implemented.

## CI coverage added

- Core client certificate renewal before expiry.
- Migration of legacy long-lived Core client certificates.
- Agent startup with an expired stored Core client certificate while its own server certificate remains valid.
- Acceptance of a newly issued Core client certificate for the same CA and node identity.
- Atomic Docker operation start/finish audit lifecycle coverage in the two-node isolation test.

## Remaining P0 release blockers

- Agent server certificate rotation and recovery.
- Immediate Agent-side revocation of stolen Core credentials.
- CA encrypted backup, restore drill, and CA rotation.
- Unified audit coverage for mutating native 1Panel API proxy routes.
- Real multi-host tests across separate machines and networks, including packet loss, clock skew, service restarts, and recovery.
- Full security review of the remote API allowlist, upload/download streaming, and privileged Agent API behavior.

Fleet should remain an opt-in, administrator-only feature until these blockers are closed.
