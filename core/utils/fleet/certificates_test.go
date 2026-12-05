package fleet

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/netip"
	"testing"
	"time"
)

const (
	testControlPlaneID = "a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	testNodeID         = "b1b2c3d4-e5f6-4789-8abc-0123456789ab"
	testOtherNodeID    = "c1b2c3d4-e5f6-4789-8abc-0123456789ab"
)

func TestFleetCertificateLifecycle(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	address := netip.MustParseAddr("10.147.17.8")
	ca, err := NewCertificateAuthority(testControlPlaneID, now, 5*365*24*time.Hour)
	if err != nil {
		t.Fatalf("NewCertificateAuthority() error = %v", err)
	}
	caKeyPEM, err := ca.PrivateKeyPEM()
	if err != nil {
		t.Fatalf("PrivateKeyPEM() error = %v", err)
	}
	loadedCA, err := LoadCertificateAuthority(ca.CertificatePEM(), caKeyPEM)
	if err != nil {
		t.Fatalf("LoadCertificateAuthority() error = %v", err)
	}

	agentKeyPEM, csrPEM, err := GenerateAgentKeyAndCSR()
	if err != nil {
		t.Fatalf("GenerateAgentKeyAndCSR() error = %v", err)
	}
	if len(agentKeyPEM) == 0 {
		t.Fatal("Agent private key was not generated")
	}

	agentCertPEM, err := loadedCA.IssueAgentCertificate(csrPEM, testControlPlaneID, testNodeID, address, now, 90*24*time.Hour)
	if err != nil {
		t.Fatalf("IssueAgentCertificate() error = %v", err)
	}
	if err := VerifyAgentCertificate(agentCertPEM, ca.CertificatePEM(), testControlPlaneID, testNodeID, address, now); err != nil {
		t.Fatalf("VerifyAgentCertificate() error = %v", err)
	}
	if err := VerifyAgentCertificate(agentCertPEM, ca.CertificatePEM(), testControlPlaneID, testOtherNodeID, address, now); err == nil {
		t.Fatal("VerifyAgentCertificate() accepted the wrong node ID")
	}
	if err := VerifyAgentCertificate(agentCertPEM, ca.CertificatePEM(), testControlPlaneID, testNodeID, netip.MustParseAddr("10.147.17.9"), now); err == nil {
		t.Fatal("VerifyAgentCertificate() accepted the wrong IP address")
	}
	if err := VerifyAgentCertificate(agentCertPEM, ca.CertificatePEM(), testOtherNodeID, testNodeID, address, now); err == nil {
		t.Fatal("VerifyAgentCertificate() accepted the wrong control-plane ID")
	}
	if err := VerifyAgentCertificate(agentCertPEM, ca.CertificatePEM(), testControlPlaneID, testNodeID, address, now.Add(91*24*time.Hour)); err == nil {
		t.Fatal("VerifyAgentCertificate() accepted an expired certificate")
	}

	coreCertPEM, coreKeyPEM, err := loadedCA.IssueControlPlaneClientCertificate(testControlPlaneID, testNodeID, now, 90*24*time.Hour)
	if err != nil {
		t.Fatalf("IssueControlPlaneClientCertificate() error = %v", err)
	}
	if len(coreKeyPEM) == 0 {
		t.Fatal("Core client private key was not generated")
	}
	if err := VerifyControlPlaneClientCertificate(coreCertPEM, ca.CertificatePEM(), testControlPlaneID, testNodeID, now); err != nil {
		t.Fatalf("VerifyControlPlaneClientCertificate() error = %v", err)
	}
	if err := VerifyControlPlaneClientCertificate(coreCertPEM, ca.CertificatePEM(), testControlPlaneID, testOtherNodeID, now); err == nil {
		t.Fatal("VerifyControlPlaneClientCertificate() accepted the wrong node ID")
	}
	if err := VerifyControlPlaneClientCertificate(coreCertPEM, ca.CertificatePEM(), testOtherNodeID, testNodeID, now); err == nil {
		t.Fatal("VerifyControlPlaneClientCertificate() accepted the wrong control-plane ID")
	}
}

func TestIssueAgentCertificateDoesNotTrustCSRSubjectOrSAN(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ca, err := NewCertificateAuthority(testControlPlaneID, now, 5*365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	maliciousCSR := &x509.CertificateRequest{
		Subject:     pkix.Name{CommonName: "other-node"},
		DNSNames:    []string{"attacker.example"},
		IPAddresses: []net.IP{net.ParseIP("8.8.8.8")},
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, maliciousCSR, key)
	if err != nil {
		t.Fatal(err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: fleetCertificateRequestPEM, Bytes: csrDER})
	certPEM, err := ca.IssueAgentCertificate(csrPEM, testControlPlaneID, testNodeID, netip.MustParseAddr("10.147.17.8"), now, 24*time.Hour)
	if err != nil {
		t.Fatalf("IssueAgentCertificate() error = %v", err)
	}
	if err := VerifyAgentCertificate(certPEM, ca.CertificatePEM(), testControlPlaneID, testNodeID, netip.MustParseAddr("10.147.17.8"), now); err != nil {
		t.Fatalf("certificate identity should come from approved registry values: %v", err)
	}
	leaf, err := parseLeafCertificate(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	if leaf.Subject.CommonName != "1Panel Fleet Agent "+testNodeID {
		t.Fatalf("certificate CN = %q, want registry node ID", leaf.Subject.CommonName)
	}
	if len(leaf.DNSNames) != 0 || len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.ParseIP("10.147.17.8")) {
		t.Fatal("certificate copied untrusted SAN values from the CSR")
	}
}

func TestFleetCertificateRejectsInvalidInputs(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if _, err := NewCertificateAuthority("not-a-uuid", now, 5*365*24*time.Hour); err == nil {
		t.Fatal("NewCertificateAuthority() accepted an invalid control-plane ID")
	}
	ca, err := NewCertificateAuthority(testControlPlaneID, now, 5*365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	validKeyPEM, validCSRPEM, err := GenerateAgentKeyAndCSR()
	if err != nil || len(validKeyPEM) == 0 {
		t.Fatal("GenerateAgentKeyAndCSR() failed")
	}
	if _, err := ca.IssueAgentCertificate(validCSRPEM, testControlPlaneID, testNodeID, netip.MustParseAddr("8.8.8.8"), now, 24*time.Hour); err == nil {
		t.Fatal("IssueAgentCertificate() accepted a public address")
	}
	if _, err := ca.IssueAgentCertificate([]byte("bad CSR"), testControlPlaneID, testNodeID, netip.MustParseAddr("10.0.0.2"), now, 24*time.Hour); err == nil {
		t.Fatal("IssueAgentCertificate() accepted a malformed CSR")
	}
	if _, err := ca.IssueAgentCertificate([]byte("bad CSR"), testControlPlaneID, "not-a-uuid", netip.MustParseAddr("10.0.0.2"), now, 24*time.Hour); err == nil {
		t.Fatal("IssueAgentCertificate() accepted an invalid node ID")
	}
	if _, err := LoadCertificateAuthority(ca.CertificatePEM(), pem.EncodeToMemory(&pem.Block{Type: fleetCertificateKeyType, Bytes: big.NewInt(1).Bytes()})); err == nil {
		t.Fatal("LoadCertificateAuthority() accepted an invalid private key")
	}
	otherCA, err := NewCertificateAuthority(testOtherNodeID, now, 5*365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	clientCert, _, err := ca.IssueControlPlaneClientCertificate(testControlPlaneID, testNodeID, now, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyControlPlaneClientCertificate(clientCert, otherCA.CertificatePEM(), testControlPlaneID, testNodeID, now); err == nil {
		t.Fatal("VerifyControlPlaneClientCertificate() accepted an untrusted CA")
	}
}
