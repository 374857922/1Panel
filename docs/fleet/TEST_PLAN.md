# Fleet test plan

## CI gates

The `Fleet foundation` workflow currently performs:

1. `go test -race -count=1 ./utils/fleet/...`
2. `go vet ./utils/fleet/...`
3. Build/test the Fleet CA and Agent commands.
4. `sh -n` each target bootstrap/install helper.
5. Start a disposable BusyBox container and exercise real Docker list/stop/start/restart operations.
6. Compile/test Core router registration, Fleet admin session boundary and migrations.
7. Build the real frontend, generate Vite auto-import declarations, then run the full TypeScript check.

The workflow uses temporary embed fixtures only to compile Core packages in CI; they are not included in production artifacts.

## Automated coverage

| Area | Test | Required assertion |
|---|---|---|
| Endpoint parser | URL/IP validation | Reject public, malformed, ambiguous and non-canonical endpoints |
| CA and identity | Certificate tests | Reject wrong CA, wrong node ID, wrong endpoint, expired cert and wrong pin |
| Enrollment | Registry lifecycle | Invitation is single-use/expiring; pending node cannot operate; approval requires exact fingerprint |
| Node lookup | Canonical name lookup | Only approved exact names resolve; invalid names are rejected |
| Lifecycle | Registry tests | Disabled/revoked node cannot start new operations |
| Agent auth | mTLS handler tests | Unpaired Core, wrong node and wrong certificate are denied |
| Native path allowlist | URL/method tests | Deny Core/auth/internal/MCP/xpack, path traversal, terminal/exec and WebSocket upgrades |
| Local Agent bridge | Unix socket test | Uses fixed socket, preserves allowed body/headers, strips credentials and routing query |
| Native remote bridge | Two-node integration | Node A request reaches only A; Node B reaches only B; browser credentials do not cross; forwarding metadata is Core-generated |
| Docker direct API | Fake Docker Engine | Only full container IDs and start/stop/restart are accepted |
| Docker live API | Disposable container | Real list/stop/start/restart state transitions succeed |
| Operation audit | Registry tests | Intent precedes side effect; confirmed/unknown states are durable; no double finalization |
| Router registration | Core router test | Community Fleet router is included in common Core routes |
| Frontend | Production build + TypeScript | Node selector, Fleet page and API types compile |

## Manual target-host validation

Before production use, test at least two physically separate hosts and a Core host:

- [ ] Core and targets are on a private/overlay network; no public Agent listener.
- [ ] Target bootstrap creates a private key locally and CSR fingerprint matches the UI.
- [ ] Wrong invitation, expired invitation, replayed token and mismatched CSR are rejected.
- [ ] Pairing import rejects a wrong CA fingerprint and a certificate that does not match the local private key.
- [ ] Target service starts only after the local 1Panel Agent socket exists.
- [ ] Health reports correct hostname, CPU architecture, CPU/memory/root-disk and capabilities.
- [ ] Core can probe each node; the node selector shows only approved, healthy, panel-proxy-capable nodes.
- [ ] Remote 1Panel version mismatch prevents switching.
- [ ] Switch between local and each remote node; verify file, container, firewall, process, SSH, website, database, app and backup pages operate on the selected host.
- [ ] Confirm Core-only settings/user/auth pages remain local.
- [ ] Upload/download small and large files; test cancellation, 4 GiB limit, slow links and interrupted transfers.
- [ ] Disable/revoke a node and verify new requests are denied. Document behavior of an already-running request.
- [ ] Restart Core, Fleet Agent and local 1Panel Agent independently; verify reconnect and recovery.
- [ ] Verify firewall allows only the Core source address and the configured private port.
- [ ] If enabling direct Docker API, confirm the service can access the Docker socket and only the intended node's containers are affected.
- [ ] Test disk-full, DB unavailable, expired cert, CA restore and clock skew.
- [ ] Inspect Core and Agent logs for secrets; confirm pairing tokens and private keys are never logged.

## Release acceptance

A green CI run is necessary but not sufficient. Production acceptance also requires:

- separate-host integration evidence;
- a documented CA backup/restore and certificate rotation procedure;
- a revocation strategy for compromised Core credentials;
- firewall and systemd review on the target distribution;
- large file transfer and failure-injection results;
- security review of every newly added Agent API route.

## Real-host read-only acceptance runner

After deploying Core and at least two distinct Linux 1Panel Agents, run
`python3 scripts/fleet-agent/acceptance.py --core https://panel.internal:9443 --nodes node-a node-b --ca /path/to/panel-ca.pem`
in a private operator shell with FLEET_TEST_COOKIE and FLEET_TEST_CSRF set to the current administrator session cookie header and CSRF token. Do not commit or paste the values into logs. System-trusted HTTPS can omit --ca.

The runner verifies the two registered node identities, health and original native routes for settings, dashboard, containers, Compose, apps, file existence, task list and backup options. It does not run mutations or prove correct physical-host routing beyond registered identity; separately compare output against each host and execute disposable Compose/file/backup/restore/upgrade scenarios on dedicated test nodes. CI checks runner syntax only; real execution requires actual installed hosts and administrator credentials.

## Mixed-architecture real-host evidence

Use at least two isolated Linux VMs or existing non-production hosts: one AMD64 and one ARM64, with different distro IDs. Install genuine matching Core/native Agent/Fleet builds using verified artifacts and keep an out-of-band console. Do not use CI compile fixtures. Set the short-lived interactive administrator cookie and CSRF token privately in the shell; never commit them or include them in report files.

```sh
python3 scripts/fleet-agent/acceptance.py --core https://panel.internal:9443 \\
  --nodes edge-amd64 edge-arm64 --require-mixed-arch --require-distinct-distros \\
  --require-environment --image busybox:1.37 --report ./fleet-evidence.json
````

The report captures only platform fields, check names and pass/fail; no response bodies or credentials. This is read-only API acceptance, not a fault-injection test. On disposable VMs separately verify install/activation after reboot, SELinux enforcing (inspect relevant AVCs locally), UFW/firewalld/nftables/iptables inventory, guarded network change and timeout rollback with an independent console, Docker image platform mismatch, backup and recovery to a disposable target, and signed Fleet upgrade with native-version continuity. Do not enable remote firewall mutation until per-provider rollback and fault injection pass. Test native Core/Agent migration on copied databases before a production upgrade.
