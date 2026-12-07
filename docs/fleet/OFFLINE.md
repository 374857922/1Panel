# Offline component bundle — existing Linux 1Panel only

Development candidate, not a production installer. The bundle contains the
community Core (embedded real frontend), native Agent (genuine verified KVM
helper), Fleet Agent, Fleet CA and deployment helpers, all for one Linux
architecture. It contains no Docker images, distro packages, app-store data,
database, credentials, or upstream first-install/1pctl scripts.

## Build

Build the frontend with `npm ci && npm run build:pro` in frontend. Obtain the
genuine architecture-specific upstream KVM helper through a trusted channel,
verify an independently obtained SHA-256, and place it under
agent/utils/vm/helper/bin/1panel-kvm-ARCH. Run
`sh scripts/fleet-agent/package-offline.sh ARCH EXPECTED_KVM_SHA256`.
The manual Fleet offline component packages workflow also accepts those
independently verified hashes; it refuses placeholder helper assets.

## Deploy

Use a trusted transfer channel and verify the archive checksum independently.
Extract into a new protected directory; run `sha256sum -c SHA256SUMS` there.
Never run scripts from an untrusted archive. The checksum alone is not a
signature. The package does not perform a fresh install or unattended native
Core/Agent upgrade. Back up the existing configuration, service definitions,
and databases; use the existing installation's documented maintenance and
migration procedure with a tested recovery path. Do not blindly replace
native components across incompatible upstream versions.

Run `sh dependencies.sh --plan` to list missing CLI packages. The explicit
local `sudo sh dependencies.sh --apply` uses configured distro repositories
and their normal transaction prompts; it may need network access. For an
air-gapped host, provide trusted distro packages/local repositories in
advance. No repository setup or Docker installation is attempted.

Run `sh preflight.sh ./fleet-agent` on the target. Enroll using bootstrap,
install and activate scripts as described in Fleet documentation. On an
already enrolled node use the signed Fleet Agent upgrade mechanism instead
of replacing it using bootstrap. Validate every service and Core mTLS
connectivity before moving to another node. Native coordinated database
migration and unattended rollback remain separate work.

### Safe staging before a coordinated maintenance window

Obtain the verifier from a separately trusted copy of the repository, not from the unverified bundle. On the target use:

```sh
python3 verify-offline.py bundle.tar.gz --sha256 TRUSTED_ARCHIVE_SHA256 --arch arm64 --stage ./verified-fleet
```
The verifier copies and hashes the same archive bytes, rejects traversal, symlinks, hard links, duplicate members, unexpected files, missing manifest entries and wrong ELF architectures, and stages all four checked binaries in a new private directory. It never executes them or modifies the existing installation. A hash taken from the same untrusted transfer is not independent authentication. The manual packaging workflow tests verification on its output before upload; a complete signed release and native maintenance transaction are still separate work.

### Cold native maintenance snapshot

For a standard installation with all three systemd units present, stop the services during a dedicated maintenance window and ensure no other process accesses the panel databases. Then run the separately trusted snapshot tool (replace paths with the real InstallDir and a new protected backup location):

```sh
sudo python3 native-upgrade-snapshot.py --base-dir /opt --snapshot /backup/1panel-before-upgrade --confirm-all-writers-stopped
```
The tool checks service state before and after capture; uses the SQLite backup API and integrity checks, preserves old binaries and per-file hashes/ownership metadata; refuses unknown DB objects and detects source changes. Keep the snapshot private and separately backed up. It intentionally does not stop services, copy certificates, service units, language files, app data, or install or restore anything. Complete configuration/credential backups and a tested migration/restore run are still required before native upgrades.

### Staged maintenance apply and cold snapshot rollback

Once the offline archive has been verified into `--stage` and a matching cold snapshot has been captured in `--snapshot` with all three systemd units stopped, apply the staged binaries atomically (verifying snapshot integrity, ELF architecture, and zero live-binary drift, with automatic compensation if installation fails mid-way):

```sh
sudo python3 native-upgrade-transaction.py apply \
  --stage ./verified-fleet --snapshot /backup/1panel-before-upgrade --arch arm64 \
  --confirm-all-writers-stopped
```

Start the services manually and verify health/migrations. If verification fails, stop the three services again and restore both the SQLite databases (clearing stale WAL/SHM/journal sidecars and running `PRAGMA quick_check` before and after) and the original binaries from the cold snapshot:

```sh
sudo python3 native-upgrade-transaction.py rollback \
  --snapshot /backup/1panel-before-upgrade --base-dir /opt \
  --confirm-all-writers-stopped
```

Both subcommands record a private `TRANSACTION.json` summary inside the snapshot directory and never start services automatically.

### beta.2 optional scheduler and lease configuration

After verifying the upgraded Core and each Agent on a test cluster, install the trusted bundled `fleet-core-scheduler.conf` in the existing Core service's systemd drop-in directory (normally `/etc/systemd/system/1panel-core.service.d/`). Preserve existing CA and control-plane settings. Run daemon-reload and restart Core during a maintenance window. Verify monitoring and grant refresh before enabling Agent lease enforcement.

For each upgraded Agent, install the bundled `fleet-agent-tasks.conf` and `fleet-agent-lease.conf` in `/etc/systemd/system/fleet-agent.service.d/`. If Docker management is needed, enable the existing Docker override separately. Do not replace an administrator's drop-ins without review. Reload systemd, restart that Agent and confirm its pinned connectivity and live authorization before continuing. Keep the persistent receipt directory `/var/lib/1panel-fleet-tasks` protected and backed up. Use the task center to test a non-critical container before scheduling production work. Core must be running with AUTHORIZATION_LEASES before Agent REQUIRE_LEASE; otherwise managed actions fail closed.

Rollback: stop writers, restore the matching pre-upgrade cold database/binary snapshot and backed-up service configuration (including drop-ins), then validate connectivity. Preserve audit and execution receipts separately; never re-dispatch a previously uncertain task simply because a snapshot was restored. Do not retire the old CA using beta.2.

### beta.3 independent upgrade bootstrap
See BETA3_INSTALL.md included in the universal package. This is an explicit root-only bootstrap for existing beta.2 installations, not a fresh OS installer. The verified universal artifact includes the local signing CLI and provisioner; no release private key is distributed.

### beta.4 reliability release
Existing beta.3 hosts must first update the independent Updater generation using the signed beta.4 package and trusted local recovery script. See the beta.4 GitHub Release notes for the exact sequence and constraints. Retain beta.3 and full independent backups.
