package registry

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBatchNodeManagement(t *testing.T) {
	s, db, csr := setup(t)
	if err := MigrateManagement(db); err != nil { t.Fatal(err) }
	m := &Management{store: s}
	ctx := context.Background()
	makeNode := func(name, endpoint string, approved bool) Node {
		t.Helper()
		i, err := m.Issue(ctx, "admin", name, endpoint, time.Minute)
		if err != nil { t.Fatal(err) }
		n, err := m.Consume(ctx, "admin", i.Token, csr)
		if err != nil { t.Fatal(err) }
		if approved {
			if err := m.Approve(ctx, "admin", n.ID, n.CSRFingerprint); err != nil { t.Fatal(err) }
		}
		return n
	}
	a := makeNode("batch-a", "https://10.0.0.2:9443", true)
	b := makeNode("batch-b", "https://10.0.0.3:9443", false)
	if err := m.UpdateMetadata(ctx, "admin", a.ID, Metadata{DisplayName:"A", Remark:"keep"}); err != nil { t.Fatal(err) }
	batch := func(action string, ids ...string) []BatchResult {
		t.Helper()
		v, err := m.BatchNodes(ctx, "admin", BatchRequest{IDs:ids, Action:action})
		if err != nil { t.Fatal(err) }
		return v
	}
	if _, err := m.BatchNodes(ctx, "admin", BatchRequest{IDs:[]string{a.ID,a.ID},Action:"disable"}); !errors.Is(err,ErrInvalidInput) { t.Fatal("duplicate IDs accepted",err) }
	if _, err := m.BatchNodes(ctx, "admin", BatchRequest{IDs:[]string{a.ID,"bad"},Action:"disable"}); !errors.Is(err,ErrInvalidInput) { t.Fatal("bad ID accepted",err) }
	if _, err := m.BatchNodes(ctx, "admin", BatchRequest{IDs:[]string{a.ID},Action:"group"}); !errors.Is(err,ErrInvalidInput) { t.Fatal("missing group accepted",err) }
	if _, err := m.BatchNodes(ctx, "", BatchRequest{IDs:[]string{a.ID},Action:"disable"}); !errors.Is(err,ErrInvalidInput) { t.Fatal("invalid actor accepted",err) }
	got := batch("disable",a.ID,b.ID)
	if len(got)!=2 || got[0].State!="confirmed" || got[1].State!="rejected" || got[0].ID!=a.ID || got[1].ID!=b.ID { t.Fatalf("partial result: %+v",got) }
	n,err:=m.Get(ctx,a.ID)
	if err!=nil || n.State!=Disabled { t.Fatalf("disable: %+v %v",n,err) }
	group:="production"
	got,err=m.BatchNodes(ctx,"admin",BatchRequest{IDs:[]string{a.ID,b.ID},Action:"group",Group:&group})
	if err!=nil || len(got)!=2 || got[0].State!="confirmed" || got[1].State!="confirmed" { t.Fatalf("group: %+v %v",got,err) }
	n,err=m.Get(ctx,a.ID)
	if err!=nil || n.Group!=group || n.DisplayName!="A" || n.Remark!="keep" { t.Fatalf("metadata lost: %+v %v",n,err) }
	if got=batch("enable",a.ID);got[0].State!="confirmed" { t.Fatalf("enable: %+v",got) }
	if got=batch("revoke",a.ID,b.ID);got[0].State!="confirmed" || got[1].State!="confirmed" { t.Fatalf("revoke: %+v",got) }
	if got=batch("enable",a.ID);got[0].State!="rejected" { t.Fatalf("revoked node enabled: %+v",got) }
	events,err:=m.Audit(ctx,0,100)
	if err!=nil { t.Fatal(err) }
	counts:=map[string]int{}
	for _,e:=range events { counts[e.Action]++ }
	if counts["node.disable"]!=1 || counts["node.enable"]!=1 || counts["node.group"]!=2 || counts["node.revoke"]!=2 { t.Fatalf("audit counts: %+v",counts) }
	cancelled,cancel:=context.WithCancel(ctx);cancel()
	got,err=m.BatchNodes(cancelled,"admin",BatchRequest{IDs:[]string{a.ID,b.ID},Action:"enable"})
	if err!=nil || len(got)!=2 || got[0].State!="not_attempted" || got[1].State!="not_attempted" { t.Fatalf("cancelled: %+v %v",got,err) }
}
