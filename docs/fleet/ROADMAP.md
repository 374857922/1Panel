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
- [x] On-demand renewal of short-lived Core client certificates.
- [x] Audited, operator-driven Agent server certificate rotation.
- [ ] Automatic Agent server certificate renewal and coordinated CA rotation with an overlap window.
- [x] Local Agent emergency revocation for the currently paired Core.
- [ ] Centralized Agent revocation propagation, CRLs or authorization leases.
- [ ] Tested CA backup/restore and disaster recovery runbook.

## Stage 2 — Node registry and health **Implemented**

- [x] Node list/detail, metadata, grouping and state transitions.
- [x] Disable, enable, revoke and delete-revoked lifecycle.
- [x] mTLS health probe and resource snapshot.
- [x] Online/stale/unreachable state and latency.
- [x] Optional periodic monitor.
- [ ] Alert routing and notification policies.
- [x] Per-node historical metrics and charts.
- [ ] Fleet-wide historical charts.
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
- [x] Native terminal WebSocket with administrator session and terminal lease revalidation.
- [x] Reusable pinned mTLS connections with a live per-request registry check.
- [x] Per-node native proxy circuit breaker with opening and recovery log events and optional HTTPS webhook delivery.
- [ ] Adaptive request timeouts and integration with panel-configured alert channels.
- [x] In-flight native proxy and management operation cancellation on registry denial and Agent-local revocation.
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
- [x] Node-first management list, grouped native host/container/site/database/maintenance shortcuts and persistent remote-node context banner.
- [x] Explicit native runtime/process HTTP allowlist, process/network/SSH session polling for community Fleet, node-scoped process data and no-store remote responses.
- [x] UUID-checked Fleet shortcuts, preflight version check, unmount-before-switch, rollback on navigation failure, and reset node-bound tabs.
- [ ] Real-world UX validation, route-by-route real-host compatibility and per-node capability display; stronger UUID binding of every native request and async mutation review remain pending.
- [ ] Localized UI and accessible keyboard interaction.
- [ ] Real multi-node user acceptance testing.

## Stage 5 — Host operations **Partial**

- [x] Native files, containers, hosts/firewall/process/SSH, websites, databases, cronjobs, apps, settings, backups, commands, groups, scripts and logs routes are included in the bridge allowlist.
- [x] Optional typed Docker list/start/stop/restart API with audit.
- [x] Large request/response streaming.
- [x] Cross-node file transfer with SHA-256 verification.
- [ ] Resumable transfer and progress reporting.
- [x] Safe bulk operations with concurrency caps, dry-run and per-node results (basic implementation).
- [x] Native deployment/app orchestration with per-node payloads and native task reconciliation (real-host validation pending).
- [ ] Firewall rule preview and rollback guard for remote nodes.
- [x] Reference checks on approved nodes before deleting a public backup account.
- [x] Native multi-node backup and restore dispatch with explicit per-node payloads (real restore validation pending).

## Stage 6 — Operational resilience **Partial**

- [ ] Credential rotation, revocation propagation and recovery.
- [ ] Circuit breakers, backoff and request deadlines by operation class.
- [ ] Audit export and tamper-evident retention.
- [x] Signed Agent self-update with atomic replacement and systemd restart.
- [x] Sequential rolling upgrade with per-node version verification and stop on failure.
- [ ] Automated rollback and version compatibility matrix.

## Stage 7 — Release and production qualification **Planned**

- [ ] Reproducible amd64/arm64 builds and signed checksums.
- [ ] Real-host test matrix: separate networks, loss, latency, firewall, restarts and large transfers.
- [ ] External security review and penetration test.
- [ ] Upgrade/uninstall and disaster-recovery runbooks.
- [ ] Stable API and release policy.

**Production gate:** do not merge into `main` or expose the Agent listener publicly until the CI suite passes, real-host tests are complete, credential rotation/revocation is designed, and the privileged API bridge has undergone security review.

- [ ] Release signing key provisioning, signed amd64/arm64 artifacts and production rollout validation.

### Recent management improvements

- [x] Cross-node installed application inventory and catalog-resolved install/upgrade forms (native per-app parameters still JSON).
- [x] Historical utilization comparison for up to eight nodes, 1/6/24h windows with five-minute averages.
- [x] Availability transition audit and reuse of existing HTTPS alert webhook delivery.
- [x] Persist acknowledged transfer bytes in paired operation records; live task-center polling and separate checksum confirmation.
- [ ] Restart-safe transfer session metadata, explicit resume and Agent staging lifecycle.
- [x] Automatic read-only reconciliation of persisted native task IDs when Fleet monitoring is enabled; resumes after Core restart without replay.
- [x] Batch provisioning of native node-local recurring backup jobs (directory/app/website/database); explicit account IDs and cron preflight.
- [ ] Central backup policy inventory, updates/deletion, account/resource preflight and run history aggregation.
- [ ] Durable mutation dispatcher and coordinated native Agent/Core upgrades.
- [ ] Real-host end-to-end acceptance of the complete Fleet workflow.

- [x] Native proxy enrollment UUID verification for selected-node Axios requests and terminal reconnects; deny legacy name-only routing after name reuse; scope persisted page cache by enrollment ID. Remaining explicit cross-node/native stream callers must be migrated for re-enrolled nodes.

- [x] Optional persistent file-copy queue (Fleet monitor enabled), atomic paired operation/audit records, bounded single worker lane, queued cancellation, queue expiry and unknown outcome on interrupted dispatch. No automatic replay of ambiguous writes; Agent-side durable chunk resume remains pending.

- [x] Explicit non-overwriting background copy recovery with stable upload ID, persisted original source SHA-256, byte-for-byte staging prefix validation, re-upload of missing/mismatched chunks, and destination readback reconciliation. Native chunk acknowledgements fsync staging data. Real Agent/Core restart tests and persistent Agent staging metadata/cleanup remain pending; overwrite and empty-file jobs cannot be resumed.

- [x] Agent-local 90-second network rollback lease using native undo actions; only Core typed network changes may apply/confirm through Fleet. New TCP/mTLS connection required to commit. Direct unsafe network and firewall writes denied; firewall provider rollback and reboot-durable network watchdog remain pending. Local native UI unaffected.

- [x] Fleet-wide and node-scoped backup policy inventory, 7/30/90-day native execution history, and unified guarded mutations (enable/disable, schedule/retention edits with native cron & target-node backup-account preflight, and confirmed deletion) preserving untouched native secrets server-side.
- [x] Responsive node workbench drawer, searchable grouped native shortcuts and node-scoped backup center.

- [x] Mixed amd64/arm64 platform metadata, distro detection without shell evaluation, pre-install ELF architecture validation and explicit Fleet cross-build target. Native ARM64 and distro smoke CI added; real VM/systemd acceptance remains pending.

- [x] Mixed-architecture upgrade dialog reads the ELF architecture before submission, snapshots selected node identities, and filters eligible nodes by architecture. Core still verifies the signature and each target's Linux/CPU platform. Upgrade different architectures in separate signed batches.

- [x] Read-only deployment preflight and node environment inventory for package managers, firewall/network tools, systemd and SELinux visibility; RPM minimal-image compatibility; CentOS Stream and openEuler userspace smoke targets. Actual package installation, SELinux policy deployment and active provider verification remain pending.

- [x] Separate retryable systemd activation from immutable pairing import; validate stored pairing without returning secrets, retain credentials after service failures and refuse overwriting custom service units. Expanded distro smoke loop including Anolis OS 23.4; independent VM service startup acceptance pending.

- [x] Architecture-specific offline component packaging with real frontend, native binaries, verified genuine KVM helper and checksum manifest; manual workflow with independent hash inputs. Existing installation only; fresh offline distro/Docker provisioning and native upgrade transaction remain pending.
- [x] Local opt-in fixed-package dependency installer (APT/DNF/YUM/Zypper); no repository changes, no automatic Docker/firewall/SELinux mutation.

- [x] Multi-node local Docker image platform inspection (read-only, engine OS/CPU, ARM variant, missing-cache vs mismatch). No registry pulls or arbitrary remote URLs. Registry manifest support and deployment-time enforcement remain pending.

- [x] Live signed Fleet upgrade preflight, process-wide rolling batch exclusion, native version and capability verification after restart, already-current no-op. Native Core/Agent upgrade transaction and migration rollback still pending.
- [x] Mixed real-host acceptance runner with required architectures/distros, optional environment and cached-image probes, sanitized JSON evidence; local SELinux label diagnostics without disabling enforcement. Actual lab run and provider-specific firewall/SELinux policy work pending.

- [x] Read-only native firewall rollback-plan preview and guarded remote rule update with Agent-local 90-second rollback lease, durable write-ahead rollback journal, fresh TCP/mTLS confirmation, and startup recovery across UFW/firewalld/iptables/nftables. Direct unguarded firewall writes remain denied; independent external watchdog and real-host fault-injection evidence remain pending.

- [x] Durable write-ahead route rollback for Netplan, networkd and ifupdown static route changes; secure journal, exclusive create, configuration and interface identity checks, startup recovery and fail-closed network mutations. NetworkManager and address changes retain process-local leases; independent watchdog and actual reboot/disconnect tests remain pending.

- [x] Independent-hash offline archive verification and private staging, exact component manifest, flat regular files only, bounded extraction, architecture validation for all native/Fleet executables and malicious-archive regression tests. No native installation or database mutation yet.

- [x] Cold maintenance snapshot tool and paired `native-upgrade-transaction.py` (`apply` / `rollback`) for standard systemd deployments: explicit quiescent-writer confirmation, service checks, SQLite backup/`quick_check`, live-binary drift verification, automatic mid-install binary compensation, WAL/SHM/journal sidecar cleanup on rollback, and regression tests. Services are still started/stopped explicitly by the operator.
