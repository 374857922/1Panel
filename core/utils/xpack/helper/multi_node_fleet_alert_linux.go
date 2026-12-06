//go:build linux && !xpack && !enterprise

package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

type fleetCircuitAlert struct {
	NodeID     string    `json:"nodeId"`
	Event      string    `json:"event"`
	OccurredAt time.Time `json:"occurredAt"`
}

type fleetAlertDelivery struct {
	endpoint string
	alert    fleetCircuitAlert
}

var (
	fleetAlertWorker sync.Once
	fleetAlertQueue  = make(chan fleetAlertDelivery, 32)
)

func reportFleetCircuit(nodeID string, open bool) {
	event := "fleet.circuit.recovered"
	if open {
		event = "fleet.circuit.opened"
	}
	reportFleetEvent(nodeID,event,time.Now().UTC(),open)
}

// ReportFleetHealth reuses the existing bounded circuit-alert webhook queue.
func ReportFleetHealth(nodeID,event string,occurredAt time.Time){
	switch event{
	case "fleet.health.unreachable","fleet.health.unconfigured","fleet.health.recovered":
		reportFleetEvent(nodeID,event,occurredAt,event!="fleet.health.recovered")
	}
}

func reportFleetEvent(nodeID,event string,occurredAt time.Time,warning bool){
	if global.LOG != nil {
		if warning {
			global.LOG.Warnf("%s node=%s", event, nodeID)
		} else {
			global.LOG.Infof("%s node=%s", event, nodeID)
		}
	}
	endpoint := fleet.Env("ALERT_WEBHOOK_URL")
	if endpoint == "" {
		return
	}
	fleetAlertWorker.Do(func() { go deliverFleetAlerts() })
	delivery := fleetAlertDelivery{
		endpoint: endpoint,
		alert: fleetCircuitAlert{NodeID: nodeID, Event: event, OccurredAt: occurredAt.UTC()},
	}
	select {
	case fleetAlertQueue <- delivery:
	default:
		if global.LOG != nil {
			global.LOG.Warnf("Fleet alert queue is full: %s node=%s", event, nodeID)
		}
	}
}

func newFleetAlertClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func deliverFleetAlerts() {
	client := newFleetAlertClient()
	for delivery := range fleetAlertQueue {
		if err := sendFleetAlert(client, delivery); err != nil && global.LOG != nil {
			// The configured URL may include a token.
			global.LOG.Warnf("Fleet alert delivery failed: %s node=%s: %v", delivery.alert.Event, delivery.alert.NodeID, err)
		}
	}
}

func sendFleetAlert(client *http.Client, delivery fleetAlertDelivery) error {
	endpoint, err := url.Parse(delivery.endpoint)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" || endpoint.Opaque != "" {
		return errors.New("invalid Fleet HTTPS webhook endpoint")
	}
	body, err := json.Marshal(delivery.alert)
	if err != nil {
		return errors.New("cannot encode Fleet alert")
	}
	req, err := http.NewRequest(http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return errors.New("cannot create Fleet alert request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("Fleet webhook request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("Fleet webhook returned an unsuccessful response")
	}
	return nil
}
