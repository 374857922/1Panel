//go:build linux && !xpack && !enterprise

package router

import "testing"

func TestFleetRouterRegistered(t *testing.T) {
	for _, route := range commonGroups() {
		if _, ok := route.(*FleetRouter); ok {
			return
		}
	}
	t.Fatal("FleetRouter is not registered in common Core routes")
}
