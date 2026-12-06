package adminapi

import (
	"strings"
	"testing"
)
func TestSSHCompensationScripts(t *testing.T){
	id:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	hash:=strings.Repeat("a",64)
	p,err:=sshPublishScript(id,hash);if err!=nil{t.Fatal(err)}
	if strings.Index(p,"ln -T -- \"$tmp\" \"$receipt\"")<0||strings.Index(p,"ln -T -- \"$tmp\" \"$receipt\"")>strings.Index(p,"ln -T -- \"$receipt\" \"$dest\""){t.Fatal("receipt must precede destination")}
	c,err:=sshCompensateScript(id,hash);if err!=nil{t.Fatal(err)}
	for _,guard:=range []string{"verify \"$receipt\"","verify \"$dest\"","test \"$dest\" -ef \"$receipt\"","test \"$state\" = not-found","pgrep -x fleet-agent","agent-pairing.json"}{
		if !strings.Contains(c,guard)||strings.Index(c,guard)>strings.Index(c,"rm -- \"$dest\""){t.Fatal("missing guard",guard)}
	}
	if strings.Contains(c,"rm -r")||strings.Contains(c,"systemctl stop"){t.Fatal("destructive compensation")}
	if _,err=sshCompensateScript(id+";id",hash);err==nil{t.Fatal("invalid ID accepted")}
	if _,err=sshPublishScript(id,hash+";id");err==nil{t.Fatal("invalid hash accepted")}
}
