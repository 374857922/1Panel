package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type guardedFirewallRuleRequest struct {
	InstanceKey string          `json:"instanceKey"`
	Scope       json.RawMessage `json:"scope"`
	Rule        json.RawMessage `json:"rule"`
	Confirm     bool            `json:"confirm"`
}

func validGuardedFirewallRequest(req guardedFirewallRuleRequest) bool {
	if !req.Confirm {
		return false
	}
	key := strings.TrimSpace(req.InstanceKey)
	if key == "" || len(key) > 128 || key != req.InstanceKey {
		return false
	}
	var scopeObj, ruleObj map[string]json.RawMessage
	if json.Unmarshal(req.Scope, &scopeObj) != nil || len(scopeObj) == 0 {
		return false
	}
	if json.Unmarshal(req.Rule, &ruleObj) != nil || len(ruleObj) == 0 {
		return false
	}
	return true
}

// guardedFirewallRuleUpdate applies a single native firewall rule edit under an
// Agent-local 90-second rollback lease with durable WAL recovery, and commits
// it only after verifying connectivity over a fresh TCP/mTLS connection.
func (a API) guardedFirewallRuleUpdate(c *gin.Context) {
	var req guardedFirewallRuleRequest
	if !read(c, &req) {
		return
	}
	if !validGuardedFirewallRequest(req) {
		fail(c, 400, "FLEET_INVALID_INPUT")
		return
	}
	ctx := c.Request.Context()
	n, _, err := a.eligibleNode(ctx, c.Param("id"), "panel-proxy")
	if err != nil {
		result(c, nil, err)
		return
	}
	client, endpoint, err := a.clientForNode(ctx, n)
	if err != nil {
		fail(c, 503, "FLEET_CLIENT_UNAVAILABLE")
		return
	}
	defer client.CloseIdleConnections()

	op, err := a.Store.BeginNativeOperation(ctx, actor(c), n, "firewall", "guarded-update", "")
	if err != nil {
		result(c, nil, err)
		return
	}
	state := "unknown"
	defer func() { finishOperation(a.Store, c, op.ID, state) }()

	watch, stop := client.watch(ctx)
	defer stop()

	token := uuid.NewString()
	body, _ := json.Marshal(map[string]any{
		"token": token,
		"update": map[string]any{
			"instanceKey": req.InstanceKey,
			"scope":       req.Scope,
			"rule":        req.Rule,
		},
	})
	applyCtx, cancel := context.WithTimeout(watch, 2*time.Minute)
	status, raw, err := fleet.RemotePanelRequest(applyCtx, client.Client, endpoint, actor(c), http.MethodPost, "/api/v2/hosts/firewall/rules/guarded/update", body)
	cancel()
	outcome, _ := nativeResponseState(status, raw, err)
	if outcome != "confirmed" {
		// Never send a commit token unless guarded apply was acknowledged.
		fail(c, 502, "FLEET_FIREWALL_CHANGE_UNCONFIRMED")
		return
	}

	// Fleet's managed transport disables HTTP keepalives, so confirmation
	// requires establishing a brand-new TCP/mTLS connection to the Agent.
	confirmCtx, done := context.WithTimeout(watch, 20*time.Second)
	defer done()
	payload, _ := json.Marshal(map[string]string{"token": token})
	status, raw, err = fleet.RemotePanelRequest(confirmCtx, client.Client, endpoint, actor(c), http.MethodPost, "/api/v2/hosts/firewall/rules/guarded/confirm", payload)
	outcome, _ = nativeResponseState(status, raw, err)
	if outcome != "confirmed" {
		fail(c, 502, "FLEET_FIREWALL_CONFIRM_UNCERTAIN")
		return
	}
	state = "confirmed"
	ok(c, gin.H{"operationId": op.ID, "state": state})
}
