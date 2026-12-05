# Fleet API contract

All Fleet administrative routes are registered under `/api/v2/core/fleet`. They require a logged-in super-admin session, HTTPS at Core, CSRF protection for mutations and a configured Fleet registry/CA. Responses use the normal 1Panel envelope:

```json
{"code":200,"data":{}}
```

## Administrative endpoints

| Method | Path | Purpose |
|---|---|---|
| POST | `/enrollments` | Create a short-lived one-time invitation |
| GET | `/enrollments` | List invitations |
| POST | `/enrollments/consume` | Consume invitation and submit target CSR |
| GET | `/summary` | Read fleet node counts and connectivity summary |
| GET | `/groups` | List distinct node groups |
| POST | `/enrollments/:id/revoke` | Revoke invitation |
| GET | `/nodes` | List registered nodes with cursor, search and filters |
| GET | `/nodes/:id` | Read node details |
| POST | `/nodes/:id/approve` | Approve a CSR fingerprint |
| PATCH | `/nodes/:id` | Update display name, group and remark |
| POST | `/nodes/:id/disable` | Block new Core-originated operations |
| POST | `/nodes/:id/enable` | Re-enable an approved node |
| POST | `/nodes/:id/revoke` | Revoke node credentials |
| DELETE | `/nodes/:id` | Delete a revoked node |
| POST | `/nodes/:id/certificate` | Issue node certificate |
| POST | `/nodes/:id/certificate/rotate` | Rotate the Agent server certificate |
| GET | `/nodes/:id/certificate` | Retrieve/verify node certificate |
| POST | `/nodes/:id/pairing` | Export public pairing data and CA fingerprint |
| POST | `/nodes/:id/probe` | Probe the paired Agent |
| GET | `/nodes/:id/health` | Read last health snapshot |
| GET | `/nodes/:id/docker/containers` | Optional direct Docker container list |
| POST | `/nodes/:id/docker/action` | Optional direct Docker lifecycle operation |
| GET | `/nodes/:id/operations` | Read recent direct Docker operation records |
| GET | `/inventory/certificates` | Inspect certificate validity and expiry for approved and disabled nodes |
| GET | `/audit` | Read Fleet audit events. Use `order=desc&before=<id>` for newest-first pages. |


### Node list filters and pagination

`GET /nodes` accepts:

| Query | Meaning |
|---|---|
| `limit` | Page size, 1–100; default 50 |
| `after` | Exclusive node-ID cursor from the previous page's last item |
| `state` | `pending`, `approved`, `disabled`, or `revoked` |
| `group` | Exact node group |
| `q` | Case-insensitive substring search over canonical name, display name, endpoint and remark |
| `connectivity` | `online`, `stale`, `unreachable`, `unconfigured`, `unknown`, or a lifecycle state |

Search and filters are applied by the database before pagination. The response remains an array of node records, preserving the existing API envelope.

`GET /summary` returns total, pending, approved, disabled, revoked, online, stale, unreachable, unconfigured and unknown counts. A node is online only when its most recent successful probe is within the three-minute freshness window.

`GET /groups` returns the sorted distinct non-empty group names currently used by nodes.

Invitation creation accepts JSON:

```json
{"name":"edge-a","endpoint":"https://10.0.0.2:9443","expiresInSeconds":600}
```

The expiry must be between 60 and 900 seconds. The endpoint must pass the private-address/port validation rules.

CSR consumption accepts:

```json
{"token":"one-time-token","csr":"-----BEGIN CERTIFICATE REQUEST-----\n..."}
```

Approval requires the exact CSR fingerprint displayed by the target CLI.

Pairing export includes the CA certificate, CA SHA-256 fingerprint, node endpoint and public certificates. It never includes the target private key. The target import command still requires the CA fingerprint copied independently from the Core UI.

### Agent server certificate inventory

`GET /inventory/certificates` lists the recorded certificate lifetime of approved and disabled nodes. The default `status=attention` includes missing, expired, not-yet-valid and expiring certificates. The warning window is 30 days. Other filters are `all`, `missing`, `expired`, `not_yet_valid`, `expiring` and `valid`. Pass the returned `nextAfter` as `after` to load another page. The response contains certificate metadata only and is available while Agents are offline.

### Manual Agent server certificate rotation

Schedule a maintenance window. The Core replaces the active pin as soon as the rotation is committed. Native traffic resumes after the target imports the returned pairing and restarts with the new certificate.

1. Obtain the current Agent certificate fingerprint from `GET /nodes/:id/certificate`. Expired certificates remain visible for maintenance and are flagged with `expired: true`.
2. Call `POST /nodes/:id/certificate/rotate` as an interactive super-admin with JSON fields `previousFingerprint` and `confirm: true`. The previous fingerprint prevents concurrent or repeated requests from replacing the certificate again.
3. Save the returned pairing data. If the response is lost after the commit, recover it with the standard pairing export.
4. On the Agent host, pass the pairing JSON on stdin to `fleet-agent -dir PATH -ca-fingerprint VERIFIED_SHA256 rotate`, then restart the Fleet Agent and run a Core probe.

The replacement keeps the enrolled node ID, endpoint and existing Agent key. This workflow renews the server certificate under the current Core CA.

## Existing node selector endpoint

The community Fleet router adds:

- `POST /api/v2/core/nodes/list`

It returns a local pseudo-node and approved Fleet nodes using the existing `Setting.NodeItem` shape. A remote node is selectable only when its last health snapshot is online and advertises the `panel-proxy` capability. The endpoint is restricted to the interactive super-admin session and direct TLS at Core. If TLS terminates at a reverse proxy, the upstream connection to Core must also use TLS.

## Direct Docker action

Request:

```json
{"id":"<full-64-character-container-id>","action":"restart"}
```

Allowed actions are `start`, `stop` and `restart`. Arbitrary container IDs, names, shell commands, Docker URLs, exec, delete and create operations are not accepted by this direct Fleet API.

A successful response contains an `operationId` and `state: "confirmed"`. If the remote response or audit finalization is uncertain, Core returns HTTP 502 and the operation is marked `unknown` when possible. Clients must not automatically retry.

## Native Agent API proxy

The native bridge does not add a second set of application endpoints. The existing 1Panel frontend continues to call its normal Agent API routes with the `CurrentNode` header. Core's proxy middleware invokes the community Fleet provider for a remote node.

Initial allowed route prefixes:

`files`, `containers`, `hosts`, `websites`, `databases`, `cronjobs`, `toolbox`, `apps`, `settings`, `backup`, `backups`, `commands`, `groups`, `script`, `logs`.

The bridge supports GET, HEAD, POST, PUT, PATCH and DELETE on allowed paths. It rejects malformed/encoded path variants, disallowed prefixes, terminal/exec/console paths and WebSocket upgrades. Core-only, auth, internal, MCP and xpack paths are excluded.

The request is streamed over the node-pinned mTLS client and then to the fixed `/etc/1panel/agent.sock` Unix socket. Request body limit is 4 GiB. Redirects are not followed automatically. Browser cookies, Authorization, API tokens and CSRF tokens are not forwarded. Core-generated forwarding metadata and operation-log headers are preserved.

## Health fields

Health snapshots can include:

- node hostname, CPU count and architecture;
- CPU utilization;
- total/available memory;
- root filesystem total/free;
- `capabilities`: `docker` and/or `panel-proxy`;
- connectivity, latency and last-seen time in the registry response.

Capabilities indicate that the Agent was configured for that feature at the time of the last successful probe; they do not guarantee that the underlying local socket remains healthy.

## Error codes

| HTTP | Code | Meaning |
|---|---|---|
| 400 | `FLEET_INVALID_INPUT` | Invalid JSON, CSR, certificate or parameters |
| 403 | `FLEET_PERMISSION_DENIED` | Missing/invalid super-admin session or TLS requirement |
| 404 | `FLEET_NOT_FOUND` | Node or invitation not found |
| 409 | `FLEET_STATE_CONFLICT` | Node state does not permit the operation |
| 409 | `FLEET_INVITATION_UNAVAILABLE` | Invitation expired, consumed or revoked |
| 502 | `FLEET_DOCKER_UNAVAILABLE` | Remote Docker operation could not be confirmed |
| 503 | `FLEET_CA_UNAVAILABLE` | Fleet CA or required credentials unavailable |

The API is under active development; this document describes the current branch, not a stable public API.

## Batch node management

`POST /api/v2/core/fleet/batch` uses the existing administrator, TLS and mutation guards.

```json
{"ids":["node-uuid-1","node-uuid-2"],"action":"group","group":"Production"}
```

Use real canonical UUIDs. The limit is 50 distinct node IDs per request.
Actions are `enable`, `disable`, `revoke`, and `group`. Only the group action accepts a group string; an empty string clears the group. The whole input is validated before mutations begin. Each node is processed independently using a transaction that includes its audit event. A group update changes only the group, not other metadata.

The response data is an ordered array of `{id,state,code?}` records:
- `confirmed`: registry mutation committed.
- `rejected`: node state or ID conflicts with the action.
- `unknown`: internal or transport outcome cannot be confirmed.
- `not_attempted`: request context expired before that node was processed.

HTTP 200 does not mean every node succeeded. Reconcile unknown outcomes against node details and audit history before retrying. Revocation cannot be undone; disabling management does not stop the server or its containers. No remote shell or Docker side effect is executed by this endpoint.

The management page supports selection within one 50-row page and shows each result separately. Its optional 30-second refresh reads the registry snapshots and pauses during selection or modal/detail interaction; it does not replace or start the server-side health monitor.

## Native management page integration

The Fleet node list and detail drawer can open the existing home, file, container,
website, MySQL, application catalog, installed applications, firewall and cronjob
pages. The sidebar and Fleet shortcuts use the same node-switch procedure:
refresh node options, check approval/online/panel-proxy eligibility and compare
the remote Agent version to the local Agent version before changing CurrentNode.
Native Agent requests then use the existing API modules and proxy middleware.

The layout recreates native page instances on a node change so keep-alive data
does not survive across nodes. Community selector failures do not silently
change the current remote node to local. Use the explicit local switch to return.

The bridge includes explicitly selected dashboard and OpenResty HTTP routes.
The dashboard system-restart endpoint and WebSocket/terminal/console remain
outside the supported bridge. Application icon URLs also carry the selected
node because browser image requests do not use the Axios interceptor.

The integration tests exercise representative paths over two independent mTLS
listeners and Unix-socket backends. The backends are test doubles; this does not
establish that every upstream native page or destructive operation is supported.
Real installed Agent/browser acceptance tests, upstream Core-only/xpack routes
and WebSocket features remain separate work.

## Native task center and file transfer integration

From an online node's detail drawer, the native task center can be opened directly
without changing the rest of the panel's selected server. The existing
`/logs/tasks/search`, `/logs/tasks/read` and task log components are reused.
The node selector refreshes when opened and displays node aliases. Switching
the task target discards the old list, resets pagination and closes old logs;
late responses are ignored and failures clear the list. Task IDs are always
interpreted in the context of the node that returned them.

The file upload drawer captures its target at open time. Duplicate-file checks,
upload chunks, empty-file uploads and cancellation use that same explicit
CurrentNode; late overwrite confirmations are ignored after drawer close,
reopen or unmount. The existing Agent resumable upload code is reused.

The two-node transport test also sends interleaved multipart chunks to separate
disk-backed test handlers, verifies full SHA-256 equality and byte-range
downloads, and exercises the original application/Compose/task/file paths.
These are transport tests with synthetic handlers, not a full real-Agent
application installation or resumable-upload acceptance test.

## Native terminal bridge (Linux community)

Nodes advertising `terminal-proxy` expose an existing terminal component from
the Fleet detail drawer. The existing local and container terminal routes and
session search/close endpoints are forwarded through an explicit WebSocket/HTTP
bridge using the same node-pinned mTLS and Unix socket transports.

Core authenticates the interactive administrator session, reconstructs the
native user/session identity, and attaches a 90-second authorization lease.
The Agent's existing 60-second revalidation and reconnect protocol renews it.
New connections require an approved node and same-origin HTTPS WebSocket
handshake. Credentials and cookies are not forwarded; no arbitrary upgrade,
SSH-host terminal or internal revocation API is opened. The original Agent
must support its current terminal authorization-lease protocol.

The client pins the target when opening a terminal and reuses that target for
reconnects even if the panel changes its selected node. Disabling a node stops
new connections/revalidation; existing sessions are bounded by the lease, not
guaranteed to close immediately. The test uses two synthetic WebSocket echo
handlers, not real SSH or Docker exec. Production terminal acceptance tests,
including logout and lost connectivity, remain required.

The Fleet Agent checks the native Agent's fixed internal lease capability over the local Unix socket before every terminal operation; an older or unavailable native Agent is rejected. The capability endpoint is not exposed remotely.

### Resource inventory and batch task outcomes

GET /api/v2/core/fleet/inventory/resources?after=&group=&limit=50 reads registry snapshots, not live remote requests. It excludes stale resource values and supports cursor paging.

Native batch operations accept a distinct body per node. Compose create/deploy both call the existing CreateCompose API exactly once: that API already runs Compose Up. The legacy {create,operate} wrapper uses only create. Native task IDs are generated by Core and recorded on the operation. For asynchronous actions an accepted response is recorded as submitted, not confirmed. POST /nodes/:id/operations/:operation/reconcile queries the original native task ID; success/failure is persisted without replaying the action. Missing task records (including synchronous app lifecycle paths) remain unconfirmed. Precheck validates payload structure and node availability, not actual remote application or backup compatibility.

Docker batches accept multiple distinct containers on a node, verify the original inventory first, execute sequentially within that node and in parallel across up to four nodes. Results include both nodeId and containerId. No implicit retry of an unconfirmed mutation.

### Persistent Fleet operations center

GET /api/v2/core/fleet/operations accepts optional nodeId, state, resourceType, before (operation UUID), limit (1–100). It returns items ordered by creation time and UUID descending and nextBefore when more items exist. It reads existing persisted operation records; request bodies and credentials are not stored. Revoked or removed nodes remain visible as historical records where available.

The Fleet operation center uses this endpoint for filtering and cursor paging. Native task reconciliation may resolve a previously unknown outcome only after querying the exact native task ID and observing a terminal status, without replaying a mutation. Generic Docker/file/Agent unknown outcomes remain unchanged. Opening logs uses the original native task log component after checking the node identity and current availability. This is not a durable dispatch queue: the original requests still execute through their existing request lifetime.

### Native Compose and file preflight

For compose.create / compose.deploy, dry-run now calls the native /containers/compose/test endpoint on each eligible node, including configuration/project-name and duplicate validation. The same check runs immediately before real dispatch; creation still occurs exactly once via the native create API. The dedicated Compose form generates the existing DTO from YAML, shared or per-node complete environment files and force-pull settings. Other operations retain native JSON mode.

File transfer dry-run now uses /files/batch/check on source and destination to verify source metadata, destination directory and same-name conflicts, including the current transfer size limit. Execution repeats these checks before recording intent and transferring. This is a point-in-time metadata check, not proof of free space, write permissions or immutable source contents; final byte verification remains mandatory.

### Cross-node application management

GET /api/v2/core/fleet/inventory/apps?limit=8&after=&group=&page=1&q= loads one bounded group of approved nodes and one page (20 items) of each node's installed applications via the existing /apps/installed/search. Only display metadata is returned, not native environment variables, Compose, credentials or error messages.

Batch app.install supports appKey + version instead of a caller-provided appDetailId. The existing /apps/detail/node/:appKey/:version resolves the local ID on each target during both preflight and execution. App lifecycle requests verify the installation through /apps/installed/info/:id; optional expectedName, expectedAppKey and expectedVersion reject stale selection, and targetVersion resolves a node-local upgrade detail ID. Existing native install/operate endpoints perform actual work and validation. Sync is synchronous; other operations may still need task reconciliation. The application UI allows one selected installation per node per request, and per-node params JSON without raw native DTOs. Preflight is not a full installation simulation.

### Historical multi-node metrics

GET /api/v2/core/fleet/inventory/metrics?nodes=uuid1,uuid2&hours=6 compares up to eight node histories over 1, 6 or 24 hours. The registry computes five-minute sample averages directly from its existing retained observations; no additional monitor or live network requests. The chart preserves nulls for missing samples and reports sample counts. These are individual node utilization averages, not weighted cluster capacity utilization.

### Node availability alerts

Health probes now persist availability transitions to the existing audit table atomically with the accepted observation. Repeated identical states do not generate duplicate events; an initial successful probe is not a recovery. GET /api/v2/core/fleet/health/alerts?before=&limit=50 and the audit dialog's health filter expose these events. The scheduled monitor and manual probe both reuse the configured HTTPS circuit-alert webhook queue (1PANEL_FLEET_ALERT_WEBHOOK_URL). Scheduled probes require 1PANEL_FLEET_MONITOR=true. The webhook is best-effort with a bounded in-memory queue; audit entries persist, but webhook delivery is not a durable retry system. Flapping nodes can generate repeated transition events. Threshold alerts for resource utilization are not implemented by this transition mechanism.

### Batch recurring backup provisioning

Use `POST /batch/native` with `action: "backup.schedule"`, per-node targets, and `dryRun: true` first. Execution requires `confirm: true`. Example target body:

```json
{"name":"fleet-daily","type":"directory","spec":"0 3 * * *","sourceDir":"/opt/data","sourceAccountIDs":"1,2","downloadAccountID":1,"retainCopies":7,"retryTimes":2,"timeout":3600}
```

Supported types: directory (one absolute directory), app (appID), website (website), database (dbType and dbName). Account IDs are node-local. Schedule uses the target node time zone, not Core time. Dry run verifies the native schedule expression, not backup credentials, resource existence or available disk space. The native plan persists on the node and can be managed from its original Cronjob page. A confirmed operation means the schedule was created, not that a backup has run. Use unique names per node; unknown responses must be checked in the native Cronjob page, not blindly replayed. Central policy inventory and run aggregation are not implemented yet.
