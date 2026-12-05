# 1Panel Fleet

1Panel Fleet is a community-oriented multi-server management extension built on top of the 1Panel `dev-v2` codebase. It aims to let one control plane manage multiple 1Panel Agents while retaining the existing 1Panel operations UI and agent capabilities.

> Status: certificate primitives, persistent enrollment registry, Linux CA storage and isolated mTLS transport implemented. Transport is not wired into Core/Agent startup or management routes; no network enrollment or remote operation UI is enabled.

## Product goals

- One control plane for multiple Linux servers.
- Reuse existing Agent APIs for Docker, Compose, files, websites, databases, firewall, monitoring, and system operations.
- Keep the Agent lightweight: managed nodes do not need a separate full Web panel.
- Support private-network deployments first, including ZeroTier overlays.
- Make secure-by-default behavior non-negotiable: mutual TLS, explicit node identity, RBAC, audit logs, and revocation.
- Keep changes isolated from upstream code so upstream `dev-v2` can be merged regularly.

## Non-goals for the first release

- Reimplementing database replication clusters. Existing `cluster_*` services manage MySQL/PostgreSQL/Redis replication and are a separate concern.
- Exposing Agent management APIs directly to the public Internet.
- Arbitrary remote shell execution as the default automation mechanism.
- Windows/macOS Agent support in the first Linux MVP.
- A replacement for Kubernetes or a general-purpose orchestration platform.

## Development baseline

- Upstream: `1Panel-dev/1Panel`
- Upstream branch: `dev-v2`
- Fork: `374857922/1Panel`
- Development branch: `feat/fleet-multi-node`
- Initial upstream base: `34fab0a0ab461c385bd2fac3b46a08e7bd13b07b`
- License inherited from upstream: GPL-3.0; distributed modifications must comply with the license.

## Documents

- [Roadmap](ROADMAP.md)
- [Architecture](ARCHITECTURE.md)
- [Security model](SECURITY.md)
- [API contract](API.md)
- [Test plan](TEST_PLAN.md)

## Current code

`core/utils/fleet` currently provides:

- `ParseAgentEndpoint`: accepts only explicit-port HTTPS endpoints on private/overlay IP addresses; rejects hostnames, public IPs, credentials, paths, query strings, fragments, and unsafe address classes.
- `GenerateEnrollmentToken`: generates a 256-bit URL-safe enrollment secret.
- `HashEnrollmentToken` / `VerifyEnrollmentToken`: validate canonical token encoding and compare token hashes in constant time.
- `NewCertificateAuthority` / `LoadCertificateAuthority`: create and load a P-256 private CA; private-key PEM is explicitly sensitive.
- `GenerateAgentKeyAndCSR`: generate the Agent key locally; only the CSR should be sent to Core.
- `IssueAgentCertificate` / `IssueControlPlaneClientCertificate`: issue node-bound server and per-node Core client certificates using registry-approved identity values.
- `VerifyAgentCertificate` / `VerifyControlPlaneClientCertificate`: verify the CA chain, EKU, node/control-plane URI identity, certificate lifetime, and registered IP SAN.

The internal `core/utils/fleet/registry` package adds SQLite/GORM migrations, name/endpoint-bound invitations, one-time consumption with rollback, CSR validation, pending approval, bounded node listing, and terminal registry revocation. Approval must match a CSR fingerprint verified out-of-band by the administrator. Approval does not issue a certificate or authorize remote access. Revocation does not yet terminate any network connections. Network admission, request limits, audit integration, certificate storage/delivery, and authorization remain required before enabling any endpoints.

## Transport foundation

The Core-side Fleet package includes TLS 1.3 configuration for both peers, per-node certificate identity, mandatory fingerprint authorization callbacks, a destination-pinned HTTP client without environment proxy/redirect/reuse, and per-request Agent authorization. Linux CA storage uses a trusted 0700 directory and atomic no-overwrite 0600 bundle publication. The private key is not encrypted at rest; protect the host and backups. Current transport tests use an isolated HTTPS server and do not activate 1Panel APIs. Existing in-flight requests are not cancelled on revocation. The registry now issues and pins an initial Agent server certificate only after approval, verifies the approved CSR fingerprint again, and denies revoked or expired nodes through a Core-side authorization callback. Agent-side client fingerprint provisioning, certificate delivery, client key persistence, rotation, Agent packaging and integration remain pending.

## Node management

The internal management service adds invitation history, audited administrator-assisted registration, node metadata/grouping, reversible disable/enable, terminal revocation and removal of revoked records. Successful mutations and redacted audit events share a transaction. Removal retains consumed invitations and audit history. Connectivity and lifecycle state are distinct; approved is not online. No remote management port is opened by this service.
