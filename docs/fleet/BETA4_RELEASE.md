# 1Panel Fleet v0.1.0-fleet-beta.4

Signed reliability beta, universal Linux AMD64 + ARM64. This is a prerelease, not a production stability certification.

## Changes

- Signed 1 MiB chunk transfer, durable resume for browser uploads, GitHub downloads and Core-to-Agent distribution (both peers must support the protocol for node resume).
- Persistent distribution retries, receiver-acknowledged progress, installation phases and per-task observed events.
- Shared maintenance admission, local runner lock and native HTTP fencing. External writers and detached native background operations still require an explicit maintenance window.
- Independent runner history, committed-state recovery, explicit cold snapshot rollback, SQLite integrity/catalog checks and commit-publication uncertainty protection.
- Reviewed beta.2 -> beta.3 -> beta.4 migration edges. Keep beta.3 as the rollback baseline.
- Signed local Updater generation maintenance, partial/cache retention and protected snapshot pruning.

## Installation / beta.3 migration

Use the existing beta.3 systemd deployment and independently backed up native databases, application data, pairing/CA and service settings. Download the universal archive, SHA256 file and fleet-release.json from this Release. Keep the already provisioned trusted beta.3 release key; the beta.4 publication workflow refuses any different key. The expected SHA256 of the raw 32-byte Ed25519 public key is e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391.

First verify the archive checksum against the trusted Release checksum; use the existing trusted beta.3 fleet-updater to import the signed archive before running any script or binary from it. This independently verifies the archive against the pinned release key. Extract the same verified bytes into a fresh root-protected directory using a trusted verify-offline.py. The existing archive entry names remain compatible with the beta.3 verifier.

On **each host**, upgrade the independent Updater generation **before** installing the new panel binaries. Beta.3's updater cannot stage its own newer generation; use the separately verified beta.4 verifier from the trusted extracted stage. Stop new management requests and drain tasks. Do not terminate an active maintenance job. Example as root, adapting paths/architecture to the host:

    systemctl disable --now fleet-updater.timer
    systemctl is-active fleet-updater.service
    python3 /root/fleet-beta4-stage/upgrade-updater.py \
      --verifier /root/fleet-beta4-stage/fleet-updater-linux-amd64 \
      --digest VERIFIED_ARCHIVE_SHA256 \
      --current-updater-version v0.1.0-fleet-beta.3 --confirm

Use fleet-updater-linux-arm64 on ARM64. The service must be inactive; inspect the resulting confirmed receipt and keep the trusted stage outside the upgraded generation. Do not re-enable the timer after an uncertain update. For an interrupted self-update, use the same trusted script with --rollback --confirm while the timer is persistently disabled, subject to version/ledger protections.

After confirming the new Updater generation, enable the timer:

    systemctl enable --now fleet-updater.timer

Then use the beta.3 release center to distribute the same signed release and queue each child installation, **one test node first**, then the remaining children, then Core separately after all jobs are settled. The old beta.3 coordinator does not enforce all new gates; observe the independent runner receipts and verify health. A local root-only --submit VERIFIED_ARCHIVE_SHA256 --confirm-maintenance path is available if the older coordinator cannot complete the request. The local runner checks the reviewed upgrade edge. Beta.2 must migrate through beta.3 first. For initial native deployment follow the existing offline installation/bootstrap instructions; beta.4 is not a new bare-metal installer.

## Acceptance and recovery

CI runs Go race tests, frontend build, Python maintenance fault injection, native HTTP maintenance tests, AMD64/ARM64 package validation, disposable-key signed import and staging, and production-key signature re-verification. It does not emulate a live multi-node systemd migration or prove all application data consistency. Use disposable VMs and test actual rollback before production.

For an interrupted native upgrade keep the timer and trusted recovery tools, inspect the durable job receipt and snapshot. Root-only --recover JOB_ID --confirm-maintenance verifies a committed result. Cold rollback additionally requires --recover-mode rollback --confirm-rollback-data-loss after saving current data. Never install an older package on a migrated database in lieu of restoring its consistent snapshot.

Remote automatic Updater self-replacement is intentionally not exposed in beta.4: the independent local recovery path remains trusted. Notifications are persistent in-panel task warnings; external guaranteed notification delivery is not implemented. Full HA Core, asynchronous native job fencing and real mixed-architecture fault acceptance remain follow-up work.
