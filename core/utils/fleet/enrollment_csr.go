package fleet

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
)

// ValidateEnrollmentCSR checks possession of a P-256 key and returns canonical
// PEM and a SHA-256 fingerprint of the DER request for out-of-band approval.
// The request's claimed subject and SANs are not trusted for issuance.
func ValidateEnrollmentCSR(data []byte) ([]byte, string, error) {
	csr, err := parseAndValidateCSR(data)
	if err != nil { return nil, "", err }
	key, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() { return nil, "", ErrInvalidCSR }
	digest := sha256.Sum256(csr.Raw)
	return pem.EncodeToMemory(&pem.Block{Type: fleetCertificateRequestPEM, Bytes: csr.Raw}), hex.EncodeToString(digest[:]), nil
}
