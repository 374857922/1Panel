package fleet

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var ErrInvalidAgentEndpoint = errors.New("invalid agent endpoint: expected an HTTPS URL on a private network address")

var sharedIPv4Prefix = netip.MustParsePrefix("100.64.0.0/10")

// AgentEndpoint is a validated HTTPS endpoint for a remote 1Panel Agent.
// Its fields are private so callers cannot bypass ParseAgentEndpoint.
type AgentEndpoint struct {
	address netip.Addr
	port    uint16
}

// ParseAgentEndpoint accepts only an HTTPS URL with an explicit port and a
// literal private/overlay IP address. Hostnames and public IPs are rejected to
// avoid DNS rebinding and accidental use as an SSRF primitive.
func ParseAgentEndpoint(raw string) (AgentEndpoint, error) {
	invalid := func() (AgentEndpoint, error) {
		return AgentEndpoint{}, ErrInvalidAgentEndpoint
	}

	if raw == "" || len(raw) > 256 || strings.TrimSpace(raw) != raw {
		return invalid()
	}

	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Opaque != "" ||
		u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || strings.Contains(raw, "#") ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return invalid()
	}

	address, err := netip.ParseAddr(u.Hostname())
	if err != nil || address.Zone() != "" {
		return invalid()
	}
	address = address.Unmap()
	if !isAllowedPrivateAddress(address) {
		return invalid()
	}

	portText := u.Port()
	if portText == "" {
		return invalid()
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return invalid()
	}

	return AgentEndpoint{address: address, port: uint16(port)}, nil
}

func isAllowedPrivateAddress(address netip.Addr) bool {
	if !address.IsValid() || address.IsLoopback() || address.IsUnspecified() ||
		address.IsMulticast() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() {
		return false
	}
	return address.IsPrivate() || (address.Is4() && sharedIPv4Prefix.Contains(address))
}

// URL returns the canonical HTTPS origin for this validated endpoint.
func (e AgentEndpoint) URL() string {
	if !e.address.IsValid() || e.port == 0 {
		return ""
	}
	return (&url.URL{
		Scheme: "https",
		Host:   net.JoinHostPort(e.address.String(), strconv.Itoa(int(e.port))),
	}).String()
}

// Address returns the normalized IP address.
func (e AgentEndpoint) Address() netip.Addr { return e.address }

// Port returns the validated TCP port.
func (e AgentEndpoint) Port() uint16 { return e.port }
