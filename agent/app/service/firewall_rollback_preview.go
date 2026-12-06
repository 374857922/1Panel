package service

import (
	"context"
	"errors"

	"github.com/1Panel-dev/1Panel/agent/app/dto"
	"github.com/1Panel-dev/1Panel/agent/utils/firewall/filter"
)

// FirewallRollbackPreview deliberately does not return commands, native
// locators, raw rules or permission to mutate the firewall directly.
type FirewallRollbackPreview struct {
	Provider              filter.Provider `json:"provider"`
	Scope                 string          `json:"scope"`
	ForwardCommands       int             `json:"forwardCommands"`
	RollbackCommands      int             `json:"rollbackCommands"`
	PlanAvailable         bool            `json:"planAvailable"`
	MutationEnabled       bool            `json:"mutationEnabled"`
	GuardedApplyAvailable bool            `json:"guardedApplyAvailable"`
}

func summarizeFirewallRollbackPlan(plan filter.CommandBatch) (FirewallRollbackPreview, error) {
	out := FirewallRollbackPreview{Provider: plan.Provider, Scope: plan.Scope.Key()}
	switch plan.Provider {
	case filter.ProviderFirewalld, filter.ProviderUFW, filter.ProviderIptables, filter.ProviderNftables:
	default:
		return out, filter.ErrUnsupportedScope
	}
	if plan.Provider != plan.Scope.Provider || plan.Scope.ValidateMVP() != nil || len(plan.Rules) != 1 || plan.CommandOnly {
		return out, errors.New("unsupported guarded firewall plan")
	}
	for _, rule := range plan.Rules {
		if rule.Operation != filter.ChangeUpdate && rule.Operation != filter.ChangeReorder {
			return out, errors.New("unsupported guarded firewall operation")
		}
		if len(rule.Commands) == 0 || len(rule.RollbackCommands) == 0 {
			return out, errors.New("native rollback plan incomplete")
		}
		if (plan.Provider == filter.ProviderFirewalld || plan.Provider == filter.ProviderUFW) && len(rule.Commands) != len(rule.RollbackCommands) {
			return out, errors.New("native rollback command pairs incomplete")
		}
		out.ForwardCommands += len(rule.Commands)
		out.RollbackCommands += len(rule.RollbackCommands)
	}
	out.PlanAvailable = true
	out.GuardedApplyAvailable = true
	return out, nil
}

func PreviewFirewallRollback(ctx context.Context, request dto.FirewallRuleUpdate) (FirewallRollbackPreview, error) {
	var out FirewallRollbackPreview
	if request.Rule == nil || request.Description != nil || request.OrderIndex != nil || request.Priority != nil || request.InstanceKey == "" || len(request.InstanceKey) > 128 {
		return out, filter.ErrInvalidRule
	}
	firewallRuleMutationMu.Lock()
	defer firewallRuleMutationMu.Unlock()
	s := newFirewallService()
	err := s.updateObservedRule(ctx, request, func(runtime filter.Adapter, snapshot filter.RuleSet, changes []filter.RuleChange) error {
		plan, err := runtime.BuildCommands(snapshot, changes)
		if err != nil {
			return err
		}
		out, err = summarizeFirewallRollbackPlan(plan)
		return err
	})
	return out, err
}
