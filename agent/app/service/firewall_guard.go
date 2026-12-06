package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/1Panel-dev/1Panel/agent/app/dto"
	"github.com/1Panel-dev/1Panel/agent/global"
	"github.com/1Panel-dev/1Panel/agent/utils/firewall/filter"
	"github.com/google/uuid"
)

const (
	firewallGuardWindow  = 90 * time.Second
	firewallJournalMax   = 1 << 20
	firewallJournalDir   = "/etc/1panel/fleet-firewall-guard"
	firewallJournalName  = "firewall.json"
)

type firewallGuardRecord struct {
	Token       string              `json:"token"`
	Provider    filter.Provider     `json:"provider"`
	Scope       filter.Scope        `json:"scope"`
	Plan        filter.CommandBatch `json:"plan"`
	Description string              `json:"description,omitempty"`
}

type pendingFirewallChange struct {
	token    string
	deadline time.Time
	undo     func() error
	commit   func() error
	timer    *time.Timer
	failed   bool
}

type firewallChangeGuard struct {
	pending *pendingFirewallChange
}

var firewallGuard firewallChangeGuard

func validFirewallGuardToken(token string) bool {
	id, err := uuid.Parse(token)
	return err == nil && id != uuid.Nil && id.String() == token
}

func (r firewallGuardRecord) validate() error {
	if !validFirewallGuardToken(r.Token) {
		return errors.New("invalid durable firewall rollback token")
	}
	if _, err := summarizeFirewallRollbackPlan(r.Plan); err != nil {
		return err
	}
	if r.Provider != r.Plan.Provider || r.Scope.Normalize().Key() != r.Plan.Scope.Normalize().Key() {
		return errors.New("durable firewall journal scope mismatch")
	}
	return nil
}

func privateFirewallJournalDir(create bool) error {
	if create {
		if err := os.Mkdir(firewallJournalDir, 0700); err != nil {
			if !os.IsExist(err) {
				return err
			}
		} else {
			parent, e := os.Open(filepath.Dir(firewallJournalDir))
			if e != nil {
				return e
			}
			if e = errors.Join(parent.Sync(), parent.Close()); e != nil {
				return e
			}
		}
	}
	st, err := os.Lstat(firewallJournalDir)
	if err != nil {
		return err
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !st.IsDir() || st.Mode().Perm() != 0700 {
		return errors.New("unsafe firewall rollback journal directory")
	}
	return nil
}

func syncFirewallJournalDir() error {
	d, err := os.Open(firewallJournalDir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func prepareFirewallJournal(r firewallGuardRecord) error {
	if err := r.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil || len(raw) > firewallJournalMax {
		return errors.New("firewall rollback record too large")
	}
	if err = privateFirewallJournalDir(true); err != nil {
		return err
	}
	temp, err := os.CreateTemp(firewallJournalDir, ".firewall-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, werr := temp.Write(raw)
	if err = errors.Join(werr, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	if err = os.Link(temp.Name(), filepath.Join(firewallJournalDir, firewallJournalName)); err != nil {
		return err
	}
	return syncFirewallJournalDir()
}

func loadFirewallJournal() (firewallGuardRecord, error) {
	var r firewallGuardRecord
	if err := privateFirewallJournalDir(false); err != nil {
		return r, err
	}
	p := filepath.Join(firewallJournalDir, firewallJournalName)
	st, err := os.Lstat(p)
	if err != nil {
		return r, err
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > firewallJournalMax {
		return r, errors.New("unsafe durable firewall journal")
	}
	fd, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return r, err
	}
	defer fd.Close()
	raw, err := io.ReadAll(io.LimitReader(fd, firewallJournalMax+1))
	if err != nil {
		return r, err
	}
	if len(raw) > firewallJournalMax || json.Unmarshal(raw, &r) != nil {
		return r, errors.New("invalid durable firewall journal")
	}
	return r, r.validate()
}

func removeFirewallJournal() error {
	if err := os.Remove(filepath.Join(firewallJournalDir, firewallJournalName)); err != nil {
		return err
	}
	return syncFirewallJournalDir()
}

func commitFirewallJournal(token string) error {
	r, err := loadFirewallJournal()
	if err != nil {
		return err
	}
	if token != r.Token {
		return errors.New("firewall journal token mismatch")
	}
	return removeFirewallJournal()
}

func pendingFirewallJournal() (bool, error) {
	_, err := loadFirewallJournal()
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func ensureFirewallGuardIdle() error {
	if firewallGuard.pending != nil {
		return errors.New("a guarded firewall change is awaiting confirmation or rollback")
	}
	pending, err := pendingFirewallJournal()
	if err != nil || pending {
		return errors.New("durable firewall recovery is pending; resolve on local console and restart Agent")
	}
	return nil
}

// All guard transitions are serialized by firewallRuleMutationMu. The rollback
// timer belongs to the Agent, not the incoming HTTP request.
func (g *firewallChangeGuard) arm(token string, undo func() error, commit func() error) {
	p := &pendingFirewallChange{
		token:    token,
		deadline: time.Now().Add(firewallGuardWindow),
		undo:     undo,
		commit:   commit,
	}
	g.pending = p
	p.timer = time.AfterFunc(firewallGuardWindow, func() {
		firewallRuleMutationMu.Lock()
		defer firewallRuleMutationMu.Unlock()
		if err := g.expire(p); err != nil && global.LOG != nil {
			global.LOG.Errorf("guarded firewall rule rollback failed: %v", err)
		}
	})
}

func (g *firewallChangeGuard) expire(p *pendingFirewallChange) error {
	if g.pending != p || p.failed {
		return nil
	}
	if err := p.undo(); err != nil {
		p.failed = true
		return err
	}
	g.pending = nil
	return nil
}

func (g *firewallChangeGuard) confirm(token string) error {
	p := g.pending
	if p == nil || p.token != token || p.failed || !time.Now().Before(p.deadline) {
		return errors.New("firewall guard missing, expired or rollback failed")
	}
	if p.commit != nil {
		if err := p.commit(); err != nil {
			return err
		}
	}
	p.timer.Stop()
	g.pending = nil
	return nil
}

func rollbackFirewallPlan(ctx context.Context, runtime filter.Adapter, plan filter.CommandBatch) error {
	if err := runtime.Rollback(ctx, plan); err != nil {
		return err
	}
	if saver, ok := runtime.(filter.RuleSaver); ok {
		return saver.SaveRules(ctx, plan.Scope)
	}
	return nil
}

// ApplyFirewallRuleGuarded validates the target rule and inverse rollback plan,
// persists a write-ahead journal before mutating the host firewall, applies the
// rule without saving persistent backend rules yet, and arms a 90-second
// rollback lease that must be confirmed over a fresh connection.
func ApplyFirewallRuleGuarded(ctx context.Context, request dto.FirewallRuleUpdate, token string) (FirewallRollbackPreview, error) {
	var out FirewallRollbackPreview
	if !validFirewallGuardToken(token) {
		return out, filter.ErrInvalidRule
	}
	if request.Rule == nil || request.Description != nil || request.OrderIndex != nil || request.Priority != nil || request.InstanceKey == "" || len(request.InstanceKey) > 128 {
		return out, filter.ErrInvalidRule
	}
	firewallRuleMutationMu.Lock()
	defer firewallRuleMutationMu.Unlock()
	if err := ensureFirewallGuardIdle(); err != nil {
		return out, err
	}
	s := newFirewallService()
	err := s.updateObservedRule(ctx, request, func(runtime filter.Adapter, snapshot filter.RuleSet, changes []filter.RuleChange) error {
		plan, err := runtime.BuildCommands(snapshot, changes)
		if err != nil {
			return err
		}
		preview, err := summarizeFirewallRollbackPlan(plan)
		if err != nil {
			return err
		}
		record := firewallGuardRecord{
			Token:       token,
			Provider:    plan.Provider,
			Scope:       plan.Scope,
			Plan:        plan,
			Description: request.Rule.Description,
		}
		if err := prepareFirewallJournal(record); err != nil {
			return err
		}
		if err := runtime.RunCommands(ctx, plan); err != nil {
			_ = removeFirewallJournal()
			return err
		}
		expected := plan.Rules[0].Expected
		description := request.Rule.Description
		undo := func() error {
			rbCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := rollbackFirewallPlan(rbCtx, runtime, plan); err != nil {
				return err
			}
			return removeFirewallJournal()
		}
		commit := func() error {
			saveCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if saver, ok := runtime.(filter.RuleSaver); ok {
				if err := saver.SaveRules(saveCtx, plan.Scope); err != nil {
					return err
				}
			}
			if err := saveFirewallDescription(saveCtx, expected, description); err != nil {
				return err
			}
			return commitFirewallJournal(token)
		}
		firewallGuard.arm(token, undo, commit)
		out = preview
		return nil
	})
	return out, err
}

func ConfirmFirewallGuard(token string) error {
	if !validFirewallGuardToken(token) {
		return errors.New("invalid firewall guard token")
	}
	firewallRuleMutationMu.Lock()
	defer firewallRuleMutationMu.Unlock()
	return firewallGuard.confirm(token)
}

// RecoverPendingFirewallChange rolls back any unconfirmed durable firewall
// journal found on Agent startup before the panel resumes normal operation.
func RecoverPendingFirewallChange(ctx context.Context) error {
	firewallRuleMutationMu.Lock()
	defer firewallRuleMutationMu.Unlock()
	r, err := loadFirewallJournal()
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	runtime, err := newFirewallService().firewallAdapter(r.Provider)
	if err != nil {
		return err
	}
	rbCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := rollbackFirewallPlan(rbCtx, runtime, r.Plan); err != nil {
		return err
	}
	return removeFirewallJournal()
}
