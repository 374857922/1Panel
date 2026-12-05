package fleet

import "testing"

func TestParseAgentEndpointAcceptsPrivateAndOverlayAddresses(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "RFC1918 IPv4", raw: "https://10.147.17.8:9443", want: "https://10.147.17.8:9443"},
		{name: "RFC6598 overlay IPv4", raw: "https://100.96.1.2:9443/", want: "https://100.96.1.2:9443"},
		{name: "ULA IPv6", raw: "https://[fd00::8]:9443", want: "https://[fd00::8]:9443"},
		{name: "IPv4 mapped IPv6", raw: "https://[::ffff:10.147.17.8]:9443", want: "https://10.147.17.8:9443"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseAgentEndpoint(tt.raw)
			if err != nil {
				t.Fatalf("ParseAgentEndpoint() error = %v", err)
			}
			if got.URL() != tt.want {
				t.Fatalf("URL() = %q, want %q", got.URL(), tt.want)
			}
		})
	}
}

func TestParseAgentEndpointRejectsUnsafeEndpoints(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ""},
		{name: "whitespace", raw: " https://10.0.0.2:9443"},
		{name: "http", raw: "http://10.0.0.2:9443"},
		{name: "hostname", raw: "https://agent.internal:9443"},
		{name: "public IP", raw: "https://8.8.8.8:9443"},
		{name: "loopback", raw: "https://127.0.0.1:9443"},
		{name: "unspecified", raw: "https://0.0.0.0:9443"},
		{name: "link local", raw: "https://169.254.1.2:9443"},
		{name: "multicast", raw: "https://224.0.0.1:9443"},
		{name: "missing port", raw: "https://10.0.0.2"},
		{name: "zero port", raw: "https://10.0.0.2:0"},
		{name: "out of range port", raw: "https://10.0.0.2:65536"},
		{name: "credentials", raw: "https://user:pass@10.0.0.2:9443"},
		{name: "path", raw: "https://10.0.0.2:9443/api"},
		{name: "query", raw: "https://10.0.0.2:9443?next=localhost"},
		{name: "fragment", raw: "https://10.0.0.2:9443#agent"},
		{name: "empty fragment", raw: "https://10.0.0.2:9443#"},
		{name: "empty query", raw: "https://10.0.0.2:9443?"},
		{name: "IPv6 zone", raw: "https://[fe80::1%25eth0]:9443"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseAgentEndpoint(tt.raw); err == nil {
				t.Fatalf("ParseAgentEndpoint(%q) unexpectedly succeeded", tt.raw)
			}
		})
	}
}

func TestZeroValueAgentEndpointHasNoURL(t *testing.T) {
	if got := (AgentEndpoint{}).URL(); got != "" {
		t.Fatalf("zero-value URL() = %q, want empty", got)
	}
}
