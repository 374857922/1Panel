package adminapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidGuardedFirewallRequest(t *testing.T) {
	valid := guardedFirewallRuleRequest{
		InstanceKey: "rule-1",
		Scope:       json.RawMessage(`{"provider":"ufw"}`),
		Rule:        json.RawMessage(`{"action":"accept"}`),
		Confirm:     true,
	}
	if !validGuardedFirewallRequest(valid) {
		t.Fatal("valid guarded firewall request rejected")
	}
	cases := []guardedFirewallRuleRequest{
		{InstanceKey: "rule-1", Scope: valid.Scope, Rule: valid.Rule, Confirm: false},
		{InstanceKey: "", Scope: valid.Scope, Rule: valid.Rule, Confirm: true},
		{InstanceKey: " rule-1 ", Scope: valid.Scope, Rule: valid.Rule, Confirm: true},
		{InstanceKey: strings.Repeat("a", 129), Scope: valid.Scope, Rule: valid.Rule, Confirm: true},
		{InstanceKey: "rule-1", Scope: json.RawMessage(`{}`), Rule: valid.Rule, Confirm: true},
		{InstanceKey: "rule-1", Scope: valid.Scope, Rule: json.RawMessage(`[]`), Confirm: true},
	}
	for i, tc := range cases {
		if validGuardedFirewallRequest(tc) {
			t.Fatalf("case %d accepted invalid guarded firewall request", i)
		}
	}
}
