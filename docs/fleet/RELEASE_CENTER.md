# Independent release center

Phase one: signed universal archive format and protected content-addressed cache.
Release tags are vMAJOR.MINOR.PATCH-fleet[-beta.N|-dev.N]. Upstream versions and Git SHAs are not semantic release versions. The signed envelope authenticates the repository, tag, revision, channel, archive name, size, SHA256 and both architecture-specific Fleet Agent signatures. An unsigned beta.2 archive is not eligible for trusted online upgrade.

Use an independently provisioned Ed25519 release key (not the cluster CA). For signing, use a protected PKCS8 private key, e.g. generated with openssl genpkey -algorithm Ed25519. Never commit or upload the private key to Core. The matching raw 32-byte public key in base64 is configured as PANEL_FLEET_UPDATE_PUBKEY on Core and update.pub on Agents. Rotate signing keys through a separate trusted maintenance process. Sign the universal archive with the new cmd/fleet-release tool after building and testing.

The cache requires a separate existing 0700 service-owned directory (PANEL_FLEET_RELEASE_DIR). It imports only authenticated archives, bounds compressed/expanded sizes and entries, checks both architectures, rejects links and nested paths, and never executes archive contents. Store no credentials in the archive. It preserves up to eight releases and rejects conflicting versions. This is staging infrastructure, not yet a native upgrade transaction.
