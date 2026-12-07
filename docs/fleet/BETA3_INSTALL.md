# Fleet beta.3 test installation (existing beta.2 systemd deployment)

This is an acceptance candidate for existing Linux 1Panel installations, not a bare-metal installer. Keep beta.2 and independent full backups of configuration, pairing/CA, service definitions, SQLite and app data. Stop other writers and use disposable VMs first. The current Updater supports the canonical binaries /usr/local/bin/1panel-core, /usr/local/bin/1panel-agent and /usr/local/sbin/fleet-agent, native Agent Unix socket and Python >= 3.9, systemd. Supply the real InstallDir and Core port; the installer refuses a different running binary layout. No network access is needed on target hosts.

## Artifact trust and signing
Obtain the universal tar.gz and SHA256 from the tested Actions run through a trusted channel. Verify the archive checksum independently. Use verify-offline.py from the exact trusted commit, not a script obtained solely from the unverified tarball. Stage into a fresh root-owned directory.

If a release signing key has not been configured on GitHub, the build artifact is not a signed online release. Sign the verified archive locally using the included fleet-release-linux-amd64 or arm64 on a trusted signing machine. A new signing key must be provisioned explicitly by the administrator; reuse the existing trusted key if one is already deployed. Example on GNU Linux:

    umask 077
    openssl genpkey -algorithm Ed25519 -out fleet-release-private.pem
    openssl pkey -in fleet-release-private.pem -pubout -outform DER | tail -c 32 | base64 > fleet-release.pub
    ./fleet-release-linux-amd64 -version v0.1.0-fleet-beta.3 -revision FULL_BUILD_SHA -archive /path/1panel-fleet-linux-all-FULL_BUILD_SHA.tar.gz -key fleet-release-private.pem -out fleet-release.json

Never copy the private key to Core or child nodes. Configure FLEET_RELEASE_SIGNING_KEY in GitHub Actions only if the operator elects to trust Actions with the release private key. Do not trust a public key supplied only alongside an untrusted archive.

## Bootstrap from beta.2 (each machine, one at a time)
Copy the verified universal tar.gz, signed fleet-release.json and independently trusted public key. As root, use the trusted verifier:

    python3 /path/to/trusted/verify-offline.py /root/1panel-fleet-linux-all-FULL_BUILD_SHA.tar.gz --sha256 TRUSTED_SHA256 --arch arm64 --stage /root/fleet-beta3-stage

Choose arm64/amd64 to match the host. On a Core host (replace /opt and 12345 with actual InstallDir and loopback panel port):

    python3 /root/fleet-beta3-stage/install-updater.py --stage /root/fleet-beta3-stage --role core --base-dir /opt --core-port 12345 --current-version v0.1.0-fleet-beta.2 --public-key /root/fleet-release.pub --offline --confirm-trusted-stage

On a child replace --role core --core-port 12345 --offline with --role agent. Review the preflight, then repeat the exact command with --apply. This installs trusted helper files, the local root-only timer, config and drop-in; it does not restart the running panel, replace existing differing files or rotate an existing release key. If a file differs, stop and review its origin before changing it.

Import the signed archive into the local cache (use /etc/1panel/fleet-release.pub on Core and /etc/1panel/fleet-agent/update.pub on child):

    /usr/local/sbin/fleet-updater -cache /var/lib/1panel-fleet-releases -pubkey-file /etc/1panel/fleet-release.pub -manifest /root/fleet-release.json -archive /root/1panel-fleet-linux-all-FULL_BUILD_SHA.tar.gz import

After draining jobs and confirming the maintenance window, enqueue the verified archive SHA256:

    python3 /usr/local/lib/1panel-fleet/fleet-updater-runner.py --submit TRUSTED_SHA256 --confirm-maintenance

    systemctl status fleet-updater.timer
    journalctl -u fleet-updater.service -n 100 --no-pager
    ls -l /var/lib/1panel-fleet-upgrade-jobs/

The timer starts the upgrade outside the old panel process. Do not submit another request if the state is unknown. Inspect the preserved cold snapshot in /var/lib/1panel-fleet-upgrade-work/JOB_ID/snapshot and seek explicit recovery. A successful local upgrade reloads the new Core/Agent code and drop-ins automatically. Confirm version, native API and pinned node connectivity. First install beta.3 on a disposable child, then other children, then Core after draining its scheduler/file jobs. Do not operate panel or application writers during maintenance. Do not downgrade against a migrated database.

## Subsequent signed releases
Once beta.3 is installed, use the new UI to import/download a NEWER signed release, distribute to mixed-architecture child nodes, submit rolling installation, verify all children, then upgrade Core separately. To test the full UI upgrade cycle you need a second signed build with a higher version, not a renamed or re-signed same-version package. No production-grade migration/rollback claim until real ARM64/AMD64 systemd tests pass. Keep snapshots and receipts; power loss may require manual recovery.

## Upgrading to beta.4
For the beta.4 release, follow the beta.4 Release notes (docs/fleet/BETA4_RELEASE.md in the source tree). Upgrade the independent Updater generation locally on every host before installing beta.4 panel components; do not assume beta.3 updates its own runner automatically.
