package fleet

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"time"
)

// GenerateAgentKeyAndCSR generates the Agent private key locally and returns
// its PEM-encoded private key and CSR. Only the CSR should be sent to Core.
func GenerateAgentKeyAndCSR() (privateKeyPEM, csrPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate Agent key: %w", err)
	}
	request := &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: "1Panel Fleet Agent"},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, request, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create Agent CSR: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal Agent key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: fleetCertificateKeyType, Bytes: keyDER}),
		pem.EncodeToMemory(&pem.Block{Type: fleetCertificateRequestPEM, Bytes: csrDER}), nil
}

// IssueAgentCertificate signs a CSR using node identity and endpoint values
// already approved and stored by Core. CSR-supplied SANs are deliberately not
// copied into the certificate.
func (ca *CertificateAuthority) IssueAgentCertificate(csrPEM []byte, controlPlaneID, nodeID string, address netip.Addr, now time.Time, validity time.Duration) ([]byte, error) {
	if !isFleetUUID(controlPlaneID) {
		return nil, ErrInvalidControlPlaneID
	}
	if !isFleetUUID(nodeID) {
		return nil, ErrInvalidNodeID
	}
	if !isAllowedPrivateAddress(address) || now.IsZero() || validity < minimumNodeCertValidity || validity > maximumNodeCertValidity {
		return nil, ErrInvalidCertificate
	}
	if ca == nil || ca.certificate == nil || ca.privateKey == nil || ca.certificate.Subject.CommonName != "1Panel Fleet CA "+controlPlaneID {
		return nil, ErrInvalidCA
	}

	csr, err := parseAndValidateCSR(csrPEM)
	if err != nil {
		return nil, err
	}
	publicKey, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || publicKey.Curve != elliptic.P256() {
		return nil, ErrInvalidCSR
	}

	notBefore := now.UTC().Add(-certificateClockSkew)
	notAfter := now.UTC().Add(validity)
	if notBefore.Before(ca.certificate.NotBefore) || notAfter.After(ca.certificate.NotAfter) {
		return nil, ErrInvalidCertificate
	}
	serial, err := newCertificateSerial()
	if err != nil {
		return nil, err
	}
	identityURI := &url.URL{Scheme: "spiffe", Host: controlPlaneID, Path: "/node/" + nodeID}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "1Panel Fleet Agent " + nodeID},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.IP(address.AsSlice())},
		URIs:         []*url.URL{identityURI},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.certificate, csr.PublicKey, ca.privateKey)
	if err != nil {
		return nil, fmt.Errorf("issue Agent certificate: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: fleetCertificatePEMType, Bytes: der}), nil
}

// IssueControlPlaneClientCertificate creates a Core client certificate used
// by Agents to authenticate the paired control plane over mTLS.
func (ca *CertificateAuthority) IssueControlPlaneClientCertificate(controlPlaneID, nodeID string, now time.Time, validity time.Duration) (certificatePEM, privateKeyPEM []byte, err error) {
	if !isFleetUUID(controlPlaneID) {
		return nil, nil, ErrInvalidControlPlaneID
	}
	if !isFleetUUID(nodeID) {
		return nil, nil, ErrInvalidNodeID
	}
	if now.IsZero() || validity < minimumNodeCertValidity || validity > maximumNodeCertValidity {
		return nil, nil, ErrInvalidCertificate
	}
	if ca == nil || ca.certificate == nil || ca.privateKey == nil || ca.certificate.Subject.CommonName != "1Panel Fleet CA "+controlPlaneID {
		return nil, nil, ErrInvalidCA
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate Core client key: %w", err)
	}
	serial, err := newCertificateSerial()
	if err != nil {
		return nil, nil, err
	}
	notBefore := now.UTC().Add(-certificateClockSkew)
	notAfter := now.UTC().Add(validity)
	if notBefore.Before(ca.certificate.NotBefore) || notAfter.After(ca.certificate.NotAfter) {
		return nil, nil, ErrInvalidCertificate
	}
	identityURI := &url.URL{Scheme: "spiffe", Host: controlPlaneID, Path: "/control-plane/" + controlPlaneID + "/node/" + nodeID}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "1Panel Fleet Control Plane " + controlPlaneID + " for " + nodeID},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:         []*url.URL{identityURI},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.certificate, &key.PublicKey, ca.privateKey)
	if err != nil {
		return nil, nil, fmt.Errorf("issue Core client certificate: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal Core client key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: fleetCertificatePEMType, Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: fleetCertificateKeyType, Bytes: keyDER}), nil
}

func parseAndValidateCSR(csrPEM []byte) (*x509.CertificateRequest, error) {
	if len(csrPEM) == 0 || len(csrPEM) > maximumCSRBytes {
		return nil, ErrInvalidCSR
	}
	block, err := decodeSinglePEM(csrPEM, fleetCertificateRequestPEM)
	if err != nil {
		return nil, ErrInvalidCSR
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		return nil, ErrInvalidCSR
	}
	return csr, nil
}
