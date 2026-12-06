# Pre-registration Fleet binary compensation

The Core journals the expected SHA256 before publishing a new Fleet executable. The target publishes a same-directory hard-link receipt before linking the destination and synchronizes filesystem state. Compensation checks root ownership, mode, canonical parent paths, exact hash and inode identity, absence of Fleet pairing/service and absence of a running Fleet Agent. It never overwrites or deletes an unrelated executable. No credentials are stored.

When enrollment fails before registration and the connection remains usable, Core attempts the narrow cleanup for up to eight seconds. If disconnected, unknown, or a guard fails, the record remains open with the artifact hash. Select that record, re-enter fresh SSH credentials, and use the explicit cleanup action. Once verified, the artifact intent is cleared. Registered nodes cannot use this compensation path. After registration only the temporary receipt is discarded, best effort.

This is NOT a general rollback of 1Panel. Native Agent service, native binary, configuration, data directories and the local CSR identity remain untouched. A partially started native Agent requires an operator to inspect it before abandoning the record or retrying. No recursive removal or service stop is performed. Test failure injection on disposable hosts before production use.

The abandon operation rejects an unresolved artifact intent; use the verified compensation action first. If the destination was changed externally, inspect on the trusted target console and preserve the conflicting artifact. A failed guard must not be bypassed automatically.
