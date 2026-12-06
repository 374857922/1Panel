# Two-phase Agent leaf rotation

The existing rotate endpoint now stages a public candidate certificate without changing the active pin. Repeating the prepare operation returns the same stored candidate. Download the returned pairing, run the existing fleet-agent rotate command on the target with the independently verified CA fingerprint, then restart only fleet-agent.service. In the rotation dialog, click verify and commit.

The commit endpoint verifies the staged leaf against the existing CA, exact node identity and endpoint, and uses a new mTLS health connection authorized exclusively by the staged fingerprint. Only after successful proof does an atomic registry transaction replace the old active pin, invalidate the probe generation and delete the staged record. Disabled/revoked nodes and concurrent pin changes fail closed. The ordinary proxy never trusts the staged pin.

This avoids invalidating the working certificate during preparation. There is still a short remote-management interruption between target activation and Core commit. No native application restart is needed. The target-side CLI currently requires a Fleet Agent restart. This is not unattended renewal, dual-CA trust, hot reload, automatic rollback or centralized revocation. If the candidate has expired or target identity differs, stop and inspect; do not force a new root or clear the registry.

## Same-CA hot reload

New Agent binaries reload a strictly newer, longer-lived leaf from the existing protected pairing file on fresh TLS handshakes (at most one disk check per second). The node ID, endpoint, CA pin and local key must match the running identity. Malformed/replayed replacements cannot evict the last valid leaf; expired leaves fail closed. Existing connections are not restarted by the Agent. A root change or legacy Agent still requires a controlled restart. Core must still verify and commit the candidate; this is not unattended renewal or a guarantee of uninterrupted remote requests.

## Opt-in unattended same-CA renewal

Install the updated Agent and Core first. On each selected Agent, install the bundled fleet-agent-renewal.conf as /etc/systemd/system/fleet-agent.service.d/renewal.conf, daemon-reload, and restart Fleet Agent once. On Core, enable PANEL_FLEET_AUTO_RENEW=true in the service environment (requires the existing MONITOR=true setting), then restart Core. Neither setting is enabled automatically on existing hosts. Validate the old active pin before enabling.

The Core sweeps approved nodes every five minutes and considers leaves with <=30 days remaining. It probes any staged candidate first, checks the opt-in endpoint on the old pinned connection, persists a candidate, sends only the new public leaf, and commits only after a fresh candidate-pinned health check. Unknown outcomes remain reconcilable. The Agent's original identity, pairing, root and authorization files remain read-only; only a signed same-key same-CA leaf is written to the separate 0700 state directory. Keep the state directory across upgrades/restarts and include it in backups. Legacy/offline nodes remain eligible for manual renewal, not TLS bypass. Already expired old leaves need manual recovery. Root rotation, automatic rollback of installed leaves, push revocation and alert delivery are separate tasks.

For manual check-pairing of an opted-in Agent, pass -renewal-dir /var/lib/1panel-fleet-renewal before the command (or set the matching environment). Never delete renewed-leaf.json just to force a rollback.
