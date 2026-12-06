# CA rollout preparation and isolated node proof

This phase does not activate or retire a root. Configure PANEL_FLEET_CA_NEXT_DIR on Core to a distinct protected candidate CA directory, with the same control plane UUID. Generate the dual-signed transition as described in CA_TRANSITION.md. All endpoints are existing administrator-only TLS/CSRF Fleet routes.

POST /ca/rollouts {confirm:true, oldFingerprint, newFingerprint, transition} creates a durable membership snapshot, including blocked pending/disabled nodes. GET /ca/rollouts and GET /ca/rollouts/ID/nodes list progress. POST /ca/rollouts/ID/nodes/NODE/stage {confirm:true} returns a public bundle, not private keys. Save the JSON data field to a protected local file on the target. It reuses the original node CSR and persists the candidate leaf separately from the active credential.

On a disposable test node, run the updated fleet-agent locally with flags before the subcommand:

fleet-agent -dir /etc/1panel/fleet-agent -ca-fingerprint NEW_SHA256 probe-transition < bundle.json

If automatic renewal is enabled, also pass -renewal-dir /var/lib/1panel-fleet-renewal. Verify the candidate fingerprint independently. The command starts a new-root-only read-only health listener on the enrolled IP at TCP 19443 for at most ten minutes, leaves the existing service untouched, and checks the original local key, current CA and transition signatures. Restrict port access to Core. If the port is already occupied, stop and inspect; do not stop any existing service.

POST /ca/rollouts/ID/nodes/NODE/probe {confirm:true} proves the staged leaf over a fresh candidate-pinned TLS connection to that fixed private IP/port, then records probe_verified. Stop the temporary listener. POST /ca/rollouts/ID/cancel {confirm:true} cancels Core authorization for the plan. The temporary listener ends on its own deadline or local Ctrl-C.

A proof is not an active-root switch, old-root rejection proof, or retirement permission. Any node membership/pin changes require reconciliation. No automated production root switch, signer migration, or retirement is enabled. Do not delete old CA files.

The certificate inventory now includes a CA preparation dialog. Readiness recomputes the full snapshot against current membership, active fingerprints, state and a ten-minute proof freshness window. New/untracked nodes, disabled or revoked nodes, changed active pins and stale proof prevent readiness. RetirementAllowed remains false even if all preparation probes pass. Cancel and recreate the plan after membership changes; there is no automatic bypass.
