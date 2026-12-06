# Root CA transition: offline preparation and explicit dual trust

This is the first implementation layer, NOT a production root switch. Core and Agent startup still use the original single-root configuration. Do not replace ca.pem or restart the production cluster with a different CA.

1. Back up the existing root, its fingerprint, Core DB and client identity directory.
2. In an independently protected empty 0700 directory, create the candidate root with fleet-ca -dir NEXT -control-plane-id UUID init. The candidate must have a later expiration than the old root.
3. Record both fingerprints independently. Run fleet-ca -dir OLD -next-dir NEXT -control-plane-id UUID -expected-fingerprint OLD_SHA256 -next-fingerprint NEW_SHA256 -overlap 168h prepare-transition > transition.json.
4. Verify via fleet-ca -control-plane-id UUID -expected-fingerprint OLD_SHA256 -next-fingerprint NEW_SHA256 verify-transition < transition.json.

The JSON is public, signed by BOTH roots, scoped to the same control-plane UUID and exact two distinct root keys. It carries a bounded 1h–30d overlap, inside both root validity periods. The explicit trust verifier and TLS builders accept either root only during that window, while preserving exact node identity, IP SAN, EKU and live peer authorization. Ordinary TLS and single-root pairing continue to reject additional trust roots. No root key is distributed.

Remaining before production: durable coordinator with per-node staged root/leaf/client state, authorization lease signer migration, explicit per-node installation and proof, offline-node recovery, old-root retirement barriers and rollback drills. Merely preparing a transition does not change trust on any running host. Never remove the old CA until all required nodes and the Core are verified on the new root.
