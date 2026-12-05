# 1Panel Fleet development roadmap

## Delivery strategy

Develop in small, reviewable slices. Every stage must compile and pass its tests before the next stage is merged. Keep the upstream `dev-v2` branch untouched; all Fleet work lands on `feat/fleet-multi-node` and later feature branches.

Priority definitions:

- **P0**: required for a safe two-node MVP.
- **P1**: required for practical day-to-day multi-node operations.
- **P2**: enterprise hardening and advanced orchestration.

## Stage 0 — repository and engineering baseline

Status: in progress.

- [x] Fork upstream `dev-v2` without changing upstream files.
- [x] Create isolated development branch `feat/fleet-multi-node`.
- [x] Document architecture, threat model, API contract, roadmap, and test plan.
- [x] Add and test endpoint-validation and enrollment-token primitives.
- [ ] Add CI jobs for Core Go tests, Agent Go tests, frontend type-check/build, and static analysis.
- [ ] Establish a repeatable local build/test guide for the repository's Go and Node versions.

Acceptance: a clean feature branch, documented design decisions, and deterministic tests for security primitives.

## Stage 1 — secure communication foundation (P0)

- [ ] Add a Fleet-specific private CA lifecycle in Core. CA private key is file-backed, permission-restricted, and never returned by an API.
- [ ] Add Agent-side key generation and CSR creation; private keys are generated and retained on the managed host.
- [ ] Add short-lived, one-time enrollment invitations. Store only a cryptographic hash; enforce expiry, one-time consumption, rate limits, and atomic consumption.
- [ ] Require explicit administrator approval before a pending node becomes active.
- [ ] Issue node-specific certificates with URI identity and IP SANs; validate issuer, EKU, URI identity, expiry, and revocation.
- [ ] Remove all `InsecureSkipVerify` use from Fleet transport. Do not reuse community XPack placeholder certificate validation.
- [ ] Add certificate renewal, rotation, revocation, and CA backup/restore design.

Acceptance: a test Agent can enroll using a one-time invitation, remains pending until approved, and can establish authenticated mTLS only after approval. Expired, replayed, revoked, wrong-CA, wrong-node, and wrong-control-plane certificates are rejected.

## Stage 2 — node registry and lifecycle (P0)

Implemented in the internal store: node/invitation schema and migration, bound invitations, atomic expiry/replay checks, pending-to-approved transition with CSR fingerprint confirmation, terminal revocation, and cursor-bounded read operations. No HTTP routes or certificate delivery yet. Revoked records retain unique names/endpoints; a deliberate replacement workflow is still needed.

- [ ] Add Core database models and migrations for nodes, enrollment invitations, and certificate metadata.
- [ ] Implement node create/list/detail/update/disable/delete operations.
- [ ] Add node labels and groups, with stable UUIDs independent of display names or IP addresses.
- [ ] Add heartbeat and health status with last-seen timestamps and stale/offline transitions.
- [ ] Record Agent version, 1Panel version, OS, architecture, CPU, memory, and selected capabilities.
- [x] Reject duplicate node names and canonical endpoints in the database.

Acceptance: a control plane can register, approve, list, disable, revoke, and remove two Linux Agents without changing the local Agent behavior.

## Stage 3 — remote request routing (P0)

- [ ] Resolve every requested node ID against the Core registry; never accept a client-supplied URL or arbitrary upstream host.
- [ ] Add a Fleet proxy path for Agent API requests while retaining the existing Unix-socket path for the local Agent.
- [ ] Preserve streaming request/response bodies and enforce request/response size limits where applicable.
- [ ] Support Agent health, ordinary HTTP APIs, file upload/download streams, and authenticated WebSocket terminal sessions.
- [ ] Strip untrusted forwarding, identity, and proxy headers; inject operator identity only after Core authentication and authorization.
- [ ] Disable redirects or validate every redirect target against the same registered node identity and endpoint policy.
- [ ] Add connection pooling, bounded timeouts, per-node concurrency limits, circuit breaking, and clear 502/504 errors.
- [ ] Ensure node-scoped authorization is checked before proxying; initially restrict node administration to authorized administrators.

Acceptance: switching between local and two remote Linux nodes runs read-only operations against the intended Agent; invalid IDs, unauthorized nodes, spoofed headers, and unregistered endpoints cannot cause requests to another host.

## Stage 4 — unified node UI (P1)

- [ ] Add a community Fleet node list and overview, independent of `isXpackOrEE` gating.
- [ ] Add node onboarding wizard and CLI join command.
- [ ] Add search, group, labels, status, version, resource summary, and last-seen display.
- [ ] Add node switcher while preserving local-node behavior and existing page components.
- [ ] Display clear stale/offline, version mismatch, certificate expiry, and permission states.

Acceptance: a user can onboard and operate a node without manually editing local storage or request headers.

## Stage 5 — operational workflows (P1)

- [ ] Add typed batch operations for service status, Docker containers, Compose projects, and application deployment.
- [ ] Add asynchronous task queue with per-node status, progress, logs, retry policy, cancellation, and idempotency keys.
- [ ] Add safe file distribution with streaming, checksums, destination allowlists, and atomic replacement.
- [ ] Add firewall and software-install operations as explicit typed tasks with preview and confirmation.
- [ ] Add bounded fan-out and partial-success reporting for batch operations.
- [ ] Do not make arbitrary shell execution a prerequisite for ordinary workflows.

## Stage 6 — enterprise governance (P2)

- [ ] Add node-scoped roles and permissions, least-privilege service identities, and approval policies for dangerous actions.
- [ ] Add immutable or tamper-evident audit events for enrollment, access, commands, configuration changes, file distribution, and certificate operations.
- [ ] Add configuration templates and drift detection; require explicit approval before applying changes.
- [ ] Add backup/restore of Fleet metadata and protected CA material.
- [ ] Add rolling Agent upgrades, health gates, rollback, and compatibility checks.
- [ ] Add alerting for node loss, certificate expiry, task failures, and version drift.

## Stage 7 — release readiness

- [ ] Linux compatibility matrix (Ubuntu, Debian, Rocky/AlmaLinux, openEuler where supported by upstream Agent).
- [ ] Two-node and 10/50/100-node load tests.
- [ ] Network fault tests: latency, packet loss, partitions, DNS/network changes, Core restart, Agent restart.
- [ ] Security tests: SSRF, TLS downgrade, certificate spoofing, replay, CSRF, RBAC bypass, path traversal, header injection, WebSocket origin/session abuse.
- [ ] Upgrade tests from a clean upstream install and rollback tests.
- [ ] Offline installation and air-gapped package verification.
- [ ] GPL-3.0 notices, attribution, release notes, SBOM, checksums, and vulnerability-reporting process.

Acceptance: documented test evidence, reproducible build artifacts, upgrade/rollback guide, and no unresolved P0 security findings.

## First two-node milestone

The first usable milestone is deliberately narrow:

1. Core runs on the control-plane Linux server.
2. Two additional Linux servers run Agent with a private-network mTLS listener.
3. An administrator issues one-time invitations, enrolls, and approves both nodes.
4. The UI can switch among local and remote nodes.
5. Dashboard, host information, Docker read-only queries, and file listing route to the selected Agent.
6. Revoking a node or certificate immediately blocks further remote operations.

Only after this milestone is stable should batch deployment, firewall changes, terminal access, and destructive actions be enabled.
