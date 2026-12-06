# SSH enrollment hardening (phase 1)

- Verify the target host public key fingerprint using a trusted console before supplying credentials. SHA256 pins are mandatory and stored per SSH host and port; mismatches fail closed before authentication. No automatic pin replacement.
- root or ordinary users with non-interactive sudo are supported. Password-required sudo is intentionally not supported.
- Existing Fleet pairing/service and stopped or broken native installations are rejected rather than overwritten.
- Enrollment uses a process-wide lock and context-bound SSH session. Failed later stages attempt registry revocation; remote files may remain and require manual inspection. No automatic replay or remote rollback is promised yet.
- Error responses avoid raw SSH stderr; the browser clears submitted authentication fields. No SSH password/private key is stored in Fleet registry.
- Durable target transaction and verified recovery, authenticated pin replacement, signed artifact verification, and real-host acceptance remain outstanding.

Additional preflight checks: duplicate node names/endpoints in the registry, IP bound to target, unused listening port, at least 512 MiB free in /usr/local, /etc and /opt, matching local Fleet artifact before native installation, and ownership/mode of existing Fleet executable. A conservative false negative must be resolved by an operator, not bypassed. Live host testing remains required.
