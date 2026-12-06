# 1Panel Fleet beta.2 — test candidate

Built from the exact release-branch commit only after frontend compilation, Fleet Go race tests, amd64/arm64 cross-builds and package checksum verification pass. This is a pre-release, not a production certification.

## Included
- Pinned SSH enrollment, sudo preflight, persistent registration checkpoints, narrowly scoped binary compensation.
- CA backup/restore, leaf rotation and renewal, authorization lease and denial, CA dual-trust preparation/isolated proof (not active-root cutover).
- Durable Core task batches, worker fencing, retries, Agent Docker receipts, lease-guarded asynchronous Docker execution and reconciliation.
- Reference-only native Compose/app/backup tasks, interval/UTC cron Docker and backup policies, ordered batches and same-action DAG dependencies, priority, failure propagation, file-worker endpoint admission checks.

## Upgrade and rollback
Keep beta.1 and a tested cold snapshot of Core/Agent databases and binaries, service definitions, pairing/CA and receipt directories. Do not simply downgrade binaries against migrated databases. Verify archive and individual file hashes through a trusted channel. Upgrade a disposable node first, then one test node at a time. See README.md in the bundle for maintenance steps and optional systemd drop-ins. No production services are automatically modified by publishing the release.

## Known limitations
No complete CA cutover/retirement, HA Core, cross-action DAG, universal native mutation locks, encrypted arbitrary app/Compose parameters, general Agent-native receipt protocol or complete application health-verified rollback. Native backup restore checks record metadata, not backup bytes. Native install only supports reference-only requests with no custom params. File worker remains a dedicated durable executor with shared endpoint admission. Task record retention is intentionally conservative: keep IDs for replay prevention. Real mixed ARM64/AMD64 acceptance and failure-injection tests are still required.
