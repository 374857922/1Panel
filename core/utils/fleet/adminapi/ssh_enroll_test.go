package adminapi

import (
	"testing"
)

func TestNormalizeSSHEnrollRequest(t *testing.T) {
	req, ep, err := normalizeSSHEnrollRequest(sshEnrollRequest{
		Name:        "edge-1",
		Endpoint:    "https://10.0.0.2:9443",
		SSHPassword: "secret",
	})
	if err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	if req.SSHHost != "10.0.0.2" || req.SSHPort != 22 || req.SSHUser != "root" || req.AuthMode != "password" || ep.URL() != "https://10.0.0.2:9443" {
		t.Fatalf("unexpected normalized values: %+v %s", req, ep.URL())
	}

	cases := []sshEnrollRequest{
		{Name: "", Endpoint: "https://10.0.0.2:9443", SSHPassword: "x"},
		{Name: "edge-1", Endpoint: "https://8.8.8.8:9443", SSHPassword: "x"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", SSHUser: "ubuntu", SSHPassword: "x"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", SSHPort: 70000, SSHPassword: "x"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", AuthMode: "password"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", AuthMode: "key"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", SSHHost: "10.0.0.2;id", SSHPassword: "x"},
	}
	for i, tc := range cases {
		if _, _, err := normalizeSSHEnrollRequest(tc); err == nil {
			t.Fatalf("case %d accepted invalid ssh enroll request", i)
		}
	}
}

func TestNormalizeTargetArch(t *testing.T) {
	if a, ok := normalizeTargetArch("x86_64"); !ok || a != "amd64" {
		t.Fatalf("x86_64 failed: %q %v", a, ok)
	}
	if a, ok := normalizeTargetArch("aarch64"); !ok || a != "arm64" {
		t.Fatalf("aarch64 failed: %q %v", a, ok)
	}
	if _, ok := normalizeTargetArch("armv7l"); ok {
		t.Fatal("unsupported arch accepted")
	}
}
