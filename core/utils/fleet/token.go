package fleet

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
)

const EnrollmentTokenBytes = 32

var ErrInvalidEnrollmentToken = errors.New("invalid enrollment token")

// GenerateEnrollmentToken creates a 256-bit, URL-safe, single-use enrollment
// secret. The caller must display it once and persist only its hash.
func GenerateEnrollmentToken() (string, error) {
	secret := make([]byte, EnrollmentTokenBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(secret), nil
}

// HashEnrollmentToken validates the canonical token encoding and returns its
// SHA-256 digest. Persist this digest instead of the bearer token.
func HashEnrollmentToken(token string) ([32]byte, error) {
	var zero [32]byte
	if len(token) != 43 {
		return zero, ErrInvalidEnrollmentToken
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(secret) != EnrollmentTokenBytes ||
		base64.RawURLEncoding.EncodeToString(secret) != token {
		return zero, ErrInvalidEnrollmentToken
	}
	return sha256.Sum256(secret), nil
}

// VerifyEnrollmentToken compares a presented token with a stored digest using
// constant-time comparison. Expiry and one-time consumption must be enforced
// transactionally by the persistence layer.
func VerifyEnrollmentToken(token string, expectedHash [32]byte) bool {
	actualHash, err := HashEnrollmentToken(token)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(actualHash[:], expectedHash[:]) == 1
}
