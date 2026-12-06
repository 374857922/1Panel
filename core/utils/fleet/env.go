package fleet

import "os"

// Env reads the POSIX/systemd-valid PANEL_FLEET_<suffix> environment variable
// first (systemd ignores variable names starting with a digit in Environment=),
// falling back to the legacy 1PANEL_FLEET_<suffix> name for compatibility.
func Env(suffix string) string {
	if v := os.Getenv("PANEL_FLEET_" + suffix); v != "" {
		return v
	}
	return os.Getenv("1PANEL_FLEET_" + suffix)
}
