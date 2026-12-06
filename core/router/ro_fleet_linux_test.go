//go:build linux && !xpack && !enterprise

package router

import "testing"

func TestFleetRouterRegistered(t *testing.T) {
	count := 0
	for _, route := range RouterGroups() {
		if _, ok := route.(*FleetRouter); ok {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected FleetRouter to be registered exactly once in Core routes, got %d", count)
	}
}
