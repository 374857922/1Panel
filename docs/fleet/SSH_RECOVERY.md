# SSH enrollment checkpoints and recovery

The Core persists installation intent and monotonic phases (prepared, native_ready, csr_ready, registered, certificate_ready, pairing_written, service_started, confirmed). The registration UUID is linked atomically with invitation consumption. Passwords, keys and passphrases are never persisted. A restart leaves unfinished records open.

For a registered record, choose it in the SSH dialog, supply fresh credentials, and verify the same host fingerprint. Recovery checks the original node UUID/endpoint/CSR and current certificate authorization. It inspects existing pairing and unit rather than deleting them; custom units are not replaced. It only starts the service if necessary and confirms via a successful pinned health probe. A lost response can be resolved by explicit recovery.

Before registration, an interrupted native installation requires operator inspection. The abandon action closes only the record (not remote files) after explicit confirmation. No destructive rollback of native application data, automatic replay, credential storage or automatic restart of existing services is implemented. A revoked/disabled node cannot be resumed.

Run failure injection at each phase, including Core restart, SSH disconnect, pairing write, service startup, and lost health response, on disposable hosts before relying on recovery.
