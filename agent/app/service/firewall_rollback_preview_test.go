package service

import (
	"testing"
	"github.com/1Panel-dev/1Panel/agent/utils/firewall/filter"
)
func TestFirewallRollbackPreview(t *testing.T){
	for _,provider:=range []filter.Provider{filter.ProviderIptables,filter.ProviderNftables,filter.ProviderUFW,filter.ProviderFirewalld}{
		scopes:=filter.ManagedInputScopes(provider)
		if len(scopes)==0{t.Fatal("missing native scope")}
		p:=filter.CommandBatch{Provider:provider,Scope:scopes[0],Rules:[]filter.RuleCommands{{Operation:filter.ChangeUpdate,Commands:[]filter.NativeCommand{{Executable:"forward"}},RollbackCommands:[]filter.NativeCommand{{Executable:"inverse"}}}}}
		out,err:=summarizeFirewallRollbackPlan(p)
		if err!=nil||!out.PlanAvailable||out.MutationEnabled||out.ForwardCommands!=1||out.RollbackCommands!=1{t.Fatalf("%s %+v %v",provider,out,err)}
		p.Rules[0].RollbackCommands=nil
		if _,err:=summarizeFirewallRollbackPlan(p);err==nil{t.Fatal("accepted missing inverse")}
	}
}
