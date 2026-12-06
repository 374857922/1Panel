# Local encrypted Fleet CA backup and recovery

The fleet-ca CLI supports backup, verify-backup and restore. It does not expose private keys or passphrases through HTTP. Backup uses scrypt (N=65536, r=8, p=1), random 32-byte salt, AES-256-GCM and a random nonce. Control-plane UUID is authenticated as associated data. Files are exclusive, 0600, and stored in an existing absolute 0700 directory owned by the service user.

## Operator workflow

Use the actual existing CA directory and control plane UUID; do not initialize a new CA for an existing cluster.

1. Create a protected backup directory. Supply a strong passphrase privately via stdin (never argv or shell history).
2. Run fleet-ca with flags before the subcommand:
   - fleet-ca -dir /existing/ca -control-plane-id UUID -backup-file /protected/backup/ca.fleetbak backup
   - fleet-ca -control-plane-id UUID -backup-file /protected/backup/ca.fleetbak -expected-fingerprint HEX verify-backup
   - fleet-ca -dir /empty/restore -control-plane-id UUID -backup-file /protected/backup/ca.fleetbak -expected-fingerprint HEX restore
3. Record the public fingerprint and control plane ID independently. Keep the encrypted backup and recovery passphrase separately, off-host.
4. Verify restored root fingerprint and sign/verify in an isolated lab before recovering production. Restore never overwrites any existing ca.pem.
5. A CA backup alone is not full cluster disaster recovery. Also back up the consistent Core database, control plane identity, node-specific client credential directories, upgrade signing material, and config. Stop writers for coherent recovery and validate nodes before reconnecting.

CA rotation and remote leaf renewal remain separate work. The certificate inventory now reports root CA validity and a 180-day warning; it does not rotate the root or deliver background notifications.
