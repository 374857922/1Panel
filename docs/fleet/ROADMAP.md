# Fleet roadmap

Status applies to the `feat/fleet-multi-node` development branch as of 2026-12-05.

## Stage 0 — Foundation **Complete**

- [x] Separate community Fleet package and Linux Agent binary.
- [x] Stable control-plane and node identifiers.
- [x] Strict private endpoint parsing and canonical node names.
- [x] Dedicated CA storage and pinned mTLS transport.
- [x] Race-enabled Go tests and CI workflow.
- [x] Documentation and threat-model baseline.

## Stage 1 — Enrollment and identity **Implemented**

- [x] Target-generated Agent key and CSR.
- [x] Short-lived one-time invitation.
- [x] Administrator CSR fingerprint approval.
- [x] Per-node Agent and Core client certificates.
- [x] Public pairing export with CA SHA-256 fingerprint.
- [x] Target-side CA-pinned pairing import.
- [ ] Automated certificate rotation and overlap window.
- [ ] Agent-side dynamic revocation/CRL or short-lived authorization leases.
- [ ] Tested CA backup/restore and disaster recovery runbook.

## Stage 2 — Node registry and health **Implemented**

- [x] Node list/detail, metadata, grouping and state transitions.
- [x] Disable, enable, revoke and delete-revoked lifecycle.
- [x] mTLS health probe and resource snapshot.
- [x] Online/stale/unreachable state and latency.
- [x] Optional periodic monitor.
- [ ] Alert routing and notification policies.
- [ ] Historical metrics and fleet-wide charts.
- [x] Database-side search/filter, group discovery and fleet summary counts.
- [x] Cursor-based frontend pagination to avoid loading the entire fleet.
- [ ] Large fleet pagination/search UX validation with 1,000+ real nodes.

## Stage 3 — Secure native Agent bridge **Implemented, limited scope**

- [x] Community `MultiNodeProvider.Proxy` uses the Fleet registry and pinned mTLS transport.
- [x] Existing 1Panel Agent APIs route through `CurrentNode`.
- [x] Fixed local Agent Unix socket; no arbitrary proxy destination.
- [x] Method/path allowlist on Core and Agent.
- [x] Header allowlist, server-generated forwarding metadata and credential stripping.
- [x] Streaming uploads/downloads with bounded request size.
- [x] Node state rechecked for new requests.
- [ ] WebSocket/terminal transport with explicit authentication and revocation.
- [ ] Per-node circuit breaker, bounded queues and adaptive timeouts.
- [ ] Agent-side dynamic revocation and in-flight cancellation.
- [ ] API compatibility contract across multiple 1Panel versions.

## Stage 4 — Native UI integration **Implemented, needs real-host validation**

- [x] Core route registration and `POST /core/nodes/list`.
- [x] Existing sidebar node selector shows approved healthy Fleet nodes.
- [x] Remote version compatibility check before switch.
- [x] Fallback to local when selected node is no longer eligible.
- [x] Fleet administration page for enrollment, approval, probe and Docker operations.
- [x] Node display-name/group/remark editing, batch health probe and revoked-node cleanup.
- [x] Fleet overview counters, server-side search, lifecycle/connectivity/group filters, invitation history and revoke.
- [x] Node detail drawer with host resource snapshot, approval metadata and lifecycle actions.
- [ ] Real-world UX validation and per-node capability display.
- [ ] Localized UI and accessible keyboard interaction.
- [ ] Real multi-node user acceptance testing.

## Stage 5 — Host operations **Partial**

- [x] Native files, containers, hosts/firewall/process/SSH, websites, databases, cronjobs, apps, settings, backups, commands, groups, scripts and logs routes are included in the bridge allowlist.
- [x] Optional typed Docker list/start/stop/restart API with audit.
- [x] Large request/response streaming.
- [ ] Resumable file transfer, checksum verification and progress reporting.
- [ ] Safe bulk operations with concurrency caps, dry-run and per-node results.
- [ ] Centralized deployment/app orchestration.
- [ ] Firewall rule preview and rollback guard for remote nodes.
- [ ] Coordinated multi-node backup and restore.

## Stage 6 — Operational resilience **Planned**

- [ ] Credential rotation, revocation propagation and recovery.
- [ ] Circuit breakers, backoff and request deadlines by operation class.
- [ ] Audit export and tamper-evident retention.
- [ ] Agent self-update with signed artifacts and rollback.
- [ ] Version compatibility matrix and rolling upgrades.

## Stage 7 — Release and production qualification **Planned**

- [ ] Reproducible amd64/arm64 builds and signed checksums.
- [ ] Real-host test matrix: separate networks, loss, latency, firewall, restarts and large transfers.
- [ ] External security review and penetration test.
- [ ] Upgrade/uninstall and disaster-recovery runbooks.
- [ ] Stable API and release policy.

**Production gate:** do not merge into `main` or expose the Agent listener publicly until the CI suite passes, real-host tests are complete, credential rotation/revocation is designed, and the privileged API bridge has undergone security review.

- [x] Signed Fleet Agent self-update handler, atomic replacement and systemd restart hook.
- [ ] Release signing key provisioning, signed amd64/arm64 artifacts and production rollout validation.
