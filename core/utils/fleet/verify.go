package fleet

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net"
	"net/netip"
	"time"
)

// VerifyAgentCertificate validates chain, serverAuth usage, node URI identity,
// and the registered private IP SAN.
func VerifyAgentCertificate(certificatePEM, rootsPEM []byte, controlPlaneID, nodeID string, address netip.Addr, now time.Time) error {
	if !isFleetUUID(controlPlaneID) {
		return ErrInvalidControlPlaneID
	}
	if !isFleetUUID(nodeID) {
		return ErrInvalidNodeID
	}
	if !isAllowedPrivateAddress(address) || now.IsZero() {
		return ErrInvalidCertificate
	}
	leaf, err := parseLeafCertificate(certificatePEM)
	if err != nil {
		return err
	}
	roots, err := parseRootPool(rootsPEM)
	if err != nil {
		return err
	}
	if err := verifyCertificateChain(leaf, roots, x509.ExtKeyUsageServerAuth, address.String(), now); err != nil {
		return err
	}
	expectedURI := "spiffe://" + controlPlaneID + "/node/" + nodeID
	if len(leaf.URIs) != 1 || leaf.URIs[0].String() != expectedURI ||
		len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.IP(address.AsSlice())) ||
		len(leaf.DNSNames) != 0 || len(leaf.EmailAddresses) != 0 {
		return ErrInvalidCertificate
	}
	return nil
}

// VerifyControlPlaneClientCertificate validates the mTLS client identity that
// an Agent accepts from its paired Core installation.
func VerifyControlPlaneClientCertificate(certificatePEM, rootsPEM []byte, controlPlaneID, nodeID string, now time.Time) error {
	if !isFleetUUID(controlPlaneID) {
		return ErrInvalidControlPlaneID
	}
	if !isFleetUUID(nodeID) {
		return ErrInvalidNodeID
	}
	if now.IsZero() {
		return ErrInvalidCertificate
	}
	leaf, err := parseLeafCertificate(certificatePEM)
	if err != nil {
		return err
	}
	roots, err := parseRootPool(rootsPEM)
	if err != nil {
		return err
	}
	if err := verifyCertificateChain(leaf, roots, x509.ExtKeyUsageClientAuth, "", now); err != nil {
		return err
	}
	expectedURI := "spiffe://" + controlPlaneID + "/control-plane/" + controlPlaneID + "/node/" + nodeID
	if len(leaf.URIs) != 1 || leaf.URIs[0].String() != expectedURI ||
		len(leaf.IPAddresses) != 0 || len(leaf.DNSNames) != 0 || len(leaf.EmailAddresses) != 0 {
		return ErrInvalidCertificate
	}
	return nil
}

func parseLeafCertificate(certificatePEM []byte) (*x509.Certificate, error) {
	block, err := decodeSinglePEM(certificatePEM, fleetCertificatePEMType)
	if err != nil {
		return nil, ErrInvalidCertificate
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, ErrInvalidCertificate
	}
	return certificate, nil
}

func parseRootPool(rootsPEM []byte) (*x509.CertPool, error) {
	block, err := decodeSinglePEM(rootsPEM, fleetCertificatePEMType)
	if err != nil {
		return nil, ErrInvalidCA
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !certificate.IsCA || !certificate.BasicConstraintsValid {
		return nil, ErrInvalidCA
	}
	pool := x509.NewCertPool()
	pool.AddCert(certificate)
	return pool, nil
}

func decodeSinglePEM(data []byte, expectedType string) (*pem.Block, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || !bytes.HasPrefix(data, []byte("-----BEGIN "+expectedType+"-----")) {
		return nil, ErrInvalidCertificate
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != expectedType || len(bytes.TrimSpace(rest)) != 0 {
		return nil, ErrInvalidCertificate
	}
	return block, nil
}

func verifyCertificateChain(leaf *x509.Certificate, roots *x509.CertPool, usage x509.ExtKeyUsage, dnsName string, now time.Time) error {
	if leaf.IsCA || leaf.KeyUsage != x509.KeyUsageDigitalSignature ||
		len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != usage || len(leaf.UnknownExtKeyUsage) != 0 {
		return ErrInvalidCertificate
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		Roots:       roots,
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{usage},
		DNSName:     dnsName,
	})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidCertificate, err)
	}
	return nil
}
