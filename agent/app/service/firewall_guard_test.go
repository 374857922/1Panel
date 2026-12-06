package service

import (
	"errors"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/agent/utils/firewall/filter"
)

func TestFirewallChangeGuardLifecycle(t *testing.T) {
	token := "a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	if !validFirewallGuardToken(token) || validFirewallGuardToken("not-a-uuid") {
		t.Fatal("token validation mismatch")
	}
	var g firewallChangeGuard
	undos, commits := 0, 0
	g.arm(token, func() error { undos++; return nil }, func() error { commits++; return nil })
	p := g.pending
	if err := g.confirm("wrong"); err == nil {
		t.Fatal("wrong token accepted")
	}
	if err := g.confirm(token); err != nil || commits != 1 || g.pending != nil {
		t.Fatalf("confirm failed: err=%v commits=%d pending=%v", err, commits, g.pending)
	}
	if err := g.expire(p); err != nil || undos != 0 {
		t.Fatal("committed guard rolled back")
	}

	g.arm(token, func() error { undos++; return nil }, func() error { commits++; return nil })
	p = g.pending
	p.timer.Stop()
	p.deadline = time.Now().Add(-time.Second)
	if err := g.confirm(token); err == nil {
		t.Fatal("expired lease accepted")
	}
	if err := g.expire(p); err != nil || undos != 1 || g.pending != nil {
		t.Fatal("expired lease did not roll back")
	}

	g.arm(token, func() error { return errors.New("rollback failed") }, nil)
	p = g.pending
	p.timer.Stop()
	if err := g.expire(p); err == nil || !p.failed || g.pending == nil {
		t.Fatal("rollback failure was not retained fail-closed")
	}
	if err := g.confirm(token); err == nil {
		t.Fatal("failed rollback was committed")
	}
}

func TestFirewallChangeGuardCommitFailureRetainsRollback(t *testing.T) {
	token := "a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	var g firewallChangeGuard
	undos := 0
	g.arm(token, func() error { undos++; return nil }, func() error { return errors.New("save failed") })
	p := g.pending
	p.timer.Stop()
	if err := g.confirm(token); err == nil || g.pending != p {
		t.Fatal("failed commit cleared pending guard")
	}
	if err := g.expire(p); err != nil || undos != 1 || g.pending != nil {
		t.Fatal("failed commit did not roll back on expiry")
	}
}

func TestFirewallGuardRecordValidation(t *testing.T) {
	token := "a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	for _, provider := range []filter.Provider{filter.ProviderIptables, filter.ProviderNftables, filter.ProviderUFW, filter.ProviderFirewalld} {
		scopes := filter.ManagedInputScopes(provider)
		if len(scopes) == 0 {
			t.Fatal("missing scope")
		}
		valid := firewallGuardRecord{
			Token:    token,
			Provider: provider,
			Scope:    scopes[0],
			Plan: filter.CommandBatch{
				Provider: provider,
				Scope:    scopes[0],
				Rules: []filter.RuleCommands{{
					Operation:        filter.ChangeUpdate,
					Commands:         []filter.NativeCommand{{Executable: "forward"}},
					RollbackCommands: []filter.NativeCommand{{Executable: "inverse"}},
				}},
			},
		}
		if err := valid.validate(); err != nil {
			t.Fatalf("%s valid record rejected: %v", provider, err)
		}
		badToken := valid
		badToken.Token = "bad"
		if err := badToken.validate(); err == nil {
			t.Fatal("bad token accepted")
		}
		badScope := valid
		badScope.Provider = filter.Provider("other")
		if err := badScope.validate(); err == nil {
			t.Fatal("mismatched provider accepted")
		}
	}
}
