//go:build linux && !xpack && !enterprise

package helper

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestFleetAlertWebhookPostsJSONWithoutFollowingRedirects(t *testing.T) {
	var redirected atomic.Bool
	events := make(chan fleetCircuitAlert, 1)
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alert":
			var received fleetCircuitAlert
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" ||
				json.NewDecoder(r.Body).Decode(&received) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			events <- received
			w.WriteHeader(http.StatusNoContent)
		case "/redirect":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
		default:
			redirected.Store(true)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer target.Close()

	client := newFleetAlertClient()
	client.Transport = target.Client().Transport
	event := fleetCircuitAlert{NodeID: "node-id", Event: "fleet.circuit.opened", OccurredAt: time.Now().UTC()}
	if err := sendFleetAlert(client, fleetAlertDelivery{endpoint: target.URL + "/alert", alert: event}); err != nil {
		t.Fatal(err)
	}
	received := <-events
	if received.NodeID != event.NodeID || received.Event != event.Event || !received.OccurredAt.Equal(event.OccurredAt) {
		t.Fatalf("unexpected webhook event: %+v", received)
	}
	if err := sendFleetAlert(client, fleetAlertDelivery{endpoint: target.URL + "/redirect", alert: event}); err == nil || redirected.Load() {
		t.Fatal("webhook redirect was followed or reported successful")
	}
	if err := sendFleetAlert(client, fleetAlertDelivery{endpoint: "http://localhost", alert: event}); err == nil {
		t.Fatal("insecure webhook URL was accepted")
	}
}
