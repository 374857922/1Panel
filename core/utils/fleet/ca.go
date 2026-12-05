package fleet

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"time"
)

const (
	minimumCACertValidity      = 365 * 24 * time.Hour
	maximumCACertValidity      = 10 * 365 * 24 * time.Hour
	minimumNodeCertValidity    = time.Hour
	maximumNodeCertValidity    = 397 * 24 * time.Hour
	certificateClockSkew       = 5 * time.Minute
	maximumCSRBytes            = 64 * 1024
	fleetCertificateKeyType    = "EC PRIVATE KEY"
	fleetCertificatePEMType    = "CERTIFICATE"
	fleetCertificateRequestPEM = "CERTIFICATE REQUEST"
)

var (
	ErrInvalidControlPlaneID = errors.New("invalid control plane ID")
	ErrInvalidNodeID         = errors.New("invalid node ID")
	ErrInvalidCertificate    = errors.New("invalid Fleet certificate")
	ErrInvalidCSR            = errors.New("invalid Fleet certificate request")
	ErrInvalidCA             = errors.New("invalid Fleet certificate authority")

	fleetUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)
)

// CertificateAuthority is an in-memory signing identity. Persist its private
// key only in a protected local file; never place it in the Fleet database or
// return it from an HTTP API.
type CertificateAuthority struct {
	certificate *x509.Certificate
	privateKey  *ecdsa.PrivateKey
}

// NewCertificateAuthority creates a self-signed P-256 root CA for one control
// plane installation.
func NewCertificateAuthority(controlPlaneID string, now time.Time, validity time.Duration) (*CertificateAuthority, error) {
	if !isFleetUUID(controlPlaneID) {
		return nil, ErrInvalidControlPlaneID
	}
	if now.IsZero() || validity < minimumCACertValidity || validity > maximumCACertValidity {
		return nil, ErrInvalidCA
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate Fleet CA key: %w", err)
	}
	serial, err := newCertificateSerial()
	if err != nil {
		return nil, err
	}

	notBefore := now.UTC().Add(-certificateClockSkew)
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "1Panel Fleet CA " + controlPlaneID},
		NotBefore:             notBefore,
		NotAfter:              now.UTC().Add(validity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("create Fleet CA certificate: %w", err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse Fleet CA certificate: %w", err)
	}
	return &CertificateAuthority{certificate: certificate, privateKey: key}, nil
}

// LoadCertificateAuthority loads a CA from PEM material. The caller is
// responsible for reading the private-key file with restrictive permissions.
func LoadCertificateAuthority(certificatePEM, privateKeyPEM []byte) (*CertificateAuthority, error) {
	certBlock, err := decodeSinglePEM(certificatePEM, fleetCertificatePEMType)
	if err != nil {
		return nil, ErrInvalidCA
	}
	certificate, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil || !certificate.IsCA || !certificate.BasicConstraintsValid || certificate.CheckSignatureFrom(certificate) != nil {
		return nil, ErrInvalidCA
	}

	keyBlock, err := decodeSinglePEM(privateKeyPEM, fleetCertificateKeyType)
	if err != nil {
		return nil, ErrInvalidCA
	}
	privateKey, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil || privateKey.Curve != elliptic.P256() {
		return nil, ErrInvalidCA
	}
	if !samePublicKey(certificate.PublicKey, &privateKey.PublicKey) {
		return nil, ErrInvalidCA
	}
	return &CertificateAuthority{certificate: certificate, privateKey: privateKey}, nil
}

// CertificatePEM returns the public root certificate.
func (ca *CertificateAuthority) CertificatePEM() []byte {
	if ca == nil || ca.certificate == nil {
		return nil
	}
	return pem.EncodeToMemory(&pem.Block{Type: fleetCertificatePEMType, Bytes: ca.certificate.Raw})
}

// PrivateKeyPEM returns sensitive CA private-key material for protected local
// persistence. Callers must never log, transmit, or store it in the database.
func (ca *CertificateAuthority) PrivateKeyPEM() ([]byte, error) {
	if ca == nil || ca.privateKey == nil {
		return nil, ErrInvalidCA
	}
	der, err := x509.MarshalECPrivateKey(ca.privateKey)
	if err != nil {
		return nil, fmt.Errorf("marshal Fleet CA private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: fleetCertificateKeyType, Bytes: der}), nil
}

func newCertificateSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("generate certificate serial: %w", err)
	}
	if serial.Sign() == 0 {
		return big.NewInt(1), nil
	}
	return serial, nil
}

func isFleetUUID(value string) bool { return fleetUUIDPattern.MatchString(value) }

func samePublicKey(left, right any) bool {
	leftDER, leftErr := x509.MarshalPKIXPublicKey(left)
	rightDER, rightErr := x509.MarshalPKIXPublicKey(right)
	return leftErr == nil && rightErr == nil && string(leftDER) == string(rightDER)
}
