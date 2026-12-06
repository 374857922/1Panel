package fleet

import "testing"

func TestEnvPrefersSystemdSafeNameAndFallsBack(t *testing.T) {
	t.Setenv("PANEL_FLEET_CA_DIR", "")
	t.Setenv("1PANEL_FLEET_CA_DIR", "/legacy/ca")
	if got := Env("CA_DIR"); got != "/legacy/ca" {
		t.Fatalf("expected legacy fallback, got %q", got)
	}
	t.Setenv("PANEL_FLEET_CA_DIR", "/systemd/ca")
	if got := Env("CA_DIR"); got != "/systemd/ca" {
		t.Fatalf("expected PANEL_FLEET_ precedence, got %q", got)
	}
}
