//go:build linux && !xpack && !enterprise

package helper

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

func TestFleetBackupCheckRouteUsesOnePathSegment(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../private", "a/b", `a\b`, "a\nb"} {
		if _, err := fleetBackupCheckRoute(name); err == nil {
			t.Fatalf("accepted ambiguous backup name %q", name)
		}
	}
	for _, name := range []string{"production", "备份 A", "account ?#", "account%2Fother"} {
		route, err := fleetBackupCheckRoute(name)
		if err != nil {
			t.Fatal(err)
		}
		target, err := url.ParseRequestURI(route)
		if err != nil || target.Path != "/api/v2/backups/check/"+name || target.RawQuery != "" ||
			!fleet.PanelAgentRequestAllowed(http.MethodGet, target, http.Header{}) {
			t.Fatalf("invalid route for %q: %s (%v)", name, route, err)
		}
	}
}

func TestFleetBackupCheckRequiresStrictSuccess(t *testing.T) {
	if !fleetBackupUnused([]byte(`{"code":200,"data":{"referenceCheckVersion":1}}`)) {
		t.Fatal("strict successful check rejected")
	}
	for _, body := range []string{`{}`, `{"code":200}`, `{"code":200,"data":null}`, `{"code":400,"data":{"referenceCheckVersion":1}}`, `invalid`} {
		if fleetBackupUnused([]byte(body)) {
			t.Fatalf("unconfirmed response accepted: %s", body)
		}
	}
}
