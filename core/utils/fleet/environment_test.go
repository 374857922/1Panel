package fleet

import (
	"reflect"
	"testing"
)

func TestEnvironmentInventory(t *testing.T){
	got:=detectTools(packageTools,func(s string)bool{return s=="dnf"||s=="yum"})
	if !reflect.DeepEqual(got,[]string{"dnf","yum"}){t.Fatal(got)}
	e:=&Environment{PackageManagers:got,FirewallTools:[]string{"nft"},NetworkTools:[]string{"ip","nmcli"},SELinux:"enforcing"}
	if !e.valid(){t.Fatal("valid inventory rejected")}
	e.FirewallTools=[]string{"nft","nft"}
	if e.valid(){t.Fatal("duplicate tool accepted")}
	e.FirewallTools=[]string{"sh"}
	if e.valid(){t.Fatal("unknown tool accepted")}
	e.FirewallTools=nil;e.SELinux="disabled"
	if e.valid(){t.Fatal("unverified SELinux state accepted")}
	if current:=CurrentEnvironment();current!=nil&&!current.valid(){t.Fatalf("invalid environment %+v",current)}
}
