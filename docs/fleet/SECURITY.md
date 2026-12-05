# Fleet security model

## Security objective

Allow a trusted 1Panel super-admin to operate approved remote 1Panel Agent APIs over a private network without exposing a generic proxy, shell or public management port.

Fleet is still a privileged remote-management system. Treat the Core CA, Core host, target Agent and Docker socket as high-value assets.

## Trust boundaries

| Asset / boundary | Main risk | Current control |
|---|---|---|
| Core CA private key | Impersonating Core or issuing rogue node credentials | Dedicated protected CA directory; explicit CA initialization; no automatic regeneration |
| Target Agent private key | Impersonating a target node | Generated on target; never exported; pairing import verifies certificate/key match |
| Node endpoint | SSRF or redirection to an attacker host | Strict private endpoint parser; canonical registered endpoint; no caller-supplied URL |
| Core-to-Agent channel | MITM or cross-node credential reuse | TLS 1.3 mTLS, per-node client certificates, pinned CA/server identity and node binding |
| Browser session | Unauthorized remote root operations | Existing Core session and CSRF middleware; Fleet requires interactive super-admin session; API-key/MCP remote requests denied |
| Agent local socket | Root-equivalent local operations | Fixed `/etc/1panel/agent.sock`; no arbitrary socket path; explicit `-panel-proxy` opt-in |
| Docker socket | Root-equivalent container/host access | Separate `-docker` opt-in; typed direct API only; optional systemd override |
| Request headers | Credential leakage or spoofed audit identity | Explicit request/response header allowlists; cookies, Authorization, CSRF and client forwarding headers are not forwarded |
| File transfer | Memory exhaustion or stalled streams | Streaming body handling, 4 GiB request cap, bounded header sizes, request context cancellation |
| Side effects | Duplicate execution after network timeout | Durable intent record; `unknown` outcome; no automatic retry |

## Authentication and authorization

- Each node has a unique Agent certificate and Core client certificate.
- The Agent requires a trusted Core client certificate and verifies the pinned Core identity.
- Core resolves the canonical node name from the registry and checks that the node remains approved/enabled before opening a remote connection.
- The native API bridge requires an interactive Core super-admin session. API-key and MCP-authenticated remote access are denied.
- The existing Core session and CSRF checks run before the native API provider. Remote native API requests and the Fleet node-list endpoint also require direct TLS at Core; a reverse proxy must re-encrypt its upstream connection rather than relying on forwarded-proto headers.
- The Fleet administrative API requires HTTPS directly at Core; forwarded-proto headers do not satisfy this check.
- A node's display name is not used as a routing authority. Routing uses the validated canonical name and registered endpoint.

## Native API bridge controls

- Both Core and Agent enforce the same path/method allowlist.
- Only known Agent API route groups are allowed. Core, auth, internal, MCP and xpack paths are denied.
- Terminal/WebSocket and container exec/console routes are denied. Upgrade headers are rejected.
- The destination is always the endpoint stored in the approved registry record.
- The Agent always dials the fixed local 1Panel Agent Unix socket. It never reads `DOCKER_HOST`, environment proxy variables or a caller-provided host/socket.
- Request headers are copied from an allowlist. Core overwrites forwarding metadata using the inbound connection; caller-supplied forwarding values are not trusted.
- Cookies, Authorization/API tokens and CSRF tokens do not cross the Core-to-Agent boundary.
- Request and response bodies are streamed; request bodies are limited to 4 GiB.
- Redirects are not automatically followed by the Agent's local socket client.
- No retries are performed for non-idempotent operations.

## Operation audit

The direct Docker lifecycle API records the actor, node UUID, container ID, action, timestamp and outcome. An intent is committed before the side effect. A timeout or lost response is recorded as `unknown`, not success or definite failure. An operator must refresh state and inspect the audit record before manually retrying.

The native 1Panel API bridge also preserves the operation-resolution metadata used by Core's existing operation logging. The direct Fleet Docker audit is not a replacement for a complete centralized audit of every native Agent API action; this remains a production-hardening item.

## Service hardening

The supplied systemd unit:

- runs as root because it must connect to the privileged local Agent socket;
- drops Linux capabilities;
- enables `NoNewPrivileges`;
- uses `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp`, kernel/control-group protections and restricted address families;
- keeps Fleet credentials read-only to the service process;
- requires the existing local Agent socket before startup.

The service is still privileged. A vulnerability in the Agent process or a compromised Core session could result in host-level impact.

## Residual risks and production requirements

1. **No Agent-side dynamic revocation:** Core denies new connections after disable/revoke, but a stolen Core client key may still authenticate directly to an Agent until certificate expiry or re-pairing.
2. **In-flight operations:** Revocation cannot cancel a request already accepted by the remote Agent.
3. **No automated rotation/CRL:** CA and client-certificate rotation procedures need to be designed, tested and documented.
4. **No terminal/WebSocket support:** Do not try to bypass the allowlist for terminal access.
5. **Root-equivalent socket access:** `agent.sock` and `docker.sock` must be treated as privileged host interfaces.
6. **Private network required:** Do not publish the Agent listener to the Internet. Firewall it to the Core source address and private/overlay interface.
7. **No external security assessment:** The CI integration test is not a penetration test or proof of production security.
8. **Real-host validation required:** Test distinct servers, different architectures, latency/loss, firewall rules, agent restarts, Core restarts and large transfers before production use.

Do not weaken the allowlist or disable certificate verification to make a route work. Add a narrowly scoped route with tests and a security review.


## Signed Fleet Agent self-updates

Remote self-update is disabled unless a root-owned, non-writable Ed25519 public-key
file exists at `/etc/1panel/fleet-agent/update.pub`. The Core and every Agent must
use the same public key. The Agent accepts only a bounded Linux ELF binary whose
SHA-256 and version/platform manifest are signed by that key. It writes a temporary
file beside the existing executable, validates the ELF architecture, fsyncs and
atomically renames it. No shell script, URL fetch, arbitrary path, or command is
accepted. The service restarts under systemd and Core verifies the reported build
version before continuing a rolling update.

Generate a dedicated keypair outside the repository:

```sh
openssl genpkey -algorithm ED25519 -out fleet-update-private.pem
openssl pkey -in fleet-update-private.pem -pubout -out fleet-update-public.pem
openssl pkey -pubin -in fleet-update-public.pem -outform DER | tail -c 32 | base64 -w0
```

Install the base64 raw 32-byte public key (the command output above) as root-owned mode 0600 at
`/etc/1panel/fleet-agent/update.pub` on each target. Configure the Core
environment variable `1PANEL_FLEET_UPDATE_PUBKEY` with the base64 raw 32-byte
public key. Store the private key only in a protected CI secret; never commit it.


After an update, the previous executable is retained as
`/usr/local/sbin/fleet-agent.previous`. If the new binary cannot start or
fails health verification, the rolling operation stops; an operator can
restore the previous binary with the root-only rollback script before retrying.
The system does not automatically overwrite a failed rollout with another
artifact.
