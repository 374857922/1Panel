package registry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

func TestProbeLifecycle(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateCredentials(db);err!=nil{t.Fatal(err)}
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	if err:=MigrateHealth(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s}
	ctx:=context.Background()
	i:=issue(t,s,"edge","https://10.0.0.2:9443")
	n,err:=s.Consume(ctx,i.Token,csr)
	if err!=nil{t.Fatal(err)}
	if err=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	n,err=m.Get(ctx,n.ID)
	if err!=nil||n.Connectivity!="unknown"{t.Fatalf("initial: %+v %v",n,err)}
	now:=s.now()
	h:=&fleet.Health{NodeID:n.ID,Protocol:fleet.ProtocolVersion,CPUs:4}
	if err=m.RecordProbe(ctx,n,now,"online",h,20);err!=nil{t.Fatal(err)}
	status,err:=m.Health(ctx,n.ID)
	if err!=nil||status.Connectivity!="online"||status.LastSeenAt==nil||status.Health==nil{t.Fatalf("online: %+v %v",status,err)}
	if err=m.RecordProbe(ctx,n,now.Add(-time.Second),"unreachable",nil,0);!errors.Is(err,ErrStateConflict){t.Fatalf("old probe: %v",err)}
	if err=m.RecordProbe(ctx,n,now.Add(time.Second),"unreachable",nil,0);err!=nil{t.Fatal(err)}
	status,err=m.Health(ctx,n.ID)
	if err!=nil||status.Connectivity!="unreachable"||!status.LastSeenAt.Equal(now){t.Fatalf("failure: %+v %v",status,err)}
	s.now=func()time.Time{return now.Add(4*time.Minute)}
	status,err=m.Health(ctx,n.ID)
	if err!=nil||status.Connectivity!="stale"{t.Fatalf("stale: %+v %v",status,err)}
	if err=m.SetEnabled(ctx,"admin",n.ID,false);err!=nil{t.Fatal(err)}
	if err=m.SetEnabled(ctx,"admin",n.ID,true);err!=nil{t.Fatal(err)}
	if err=m.RecordProbe(ctx,n,s.now(),"online",h,10);!errors.Is(err,ErrStateConflict){t.Fatalf("old generation: %v",err)}
	n,err=m.Get(ctx,n.ID)
	if err!=nil||n.Connectivity!="unknown"{t.Fatalf("reenabled: %+v %v",n,err)}
	if err=m.RecordProbe(ctx,n,s.now(),"unconfigured",nil,0);err!=nil{t.Fatal(err)}
	if err=m.Revoke(ctx,"admin",n.ID);err!=nil{t.Fatal(err)}
	if err=m.RecordProbe(ctx,n,s.now().Add(time.Second),"online",h,10);!errors.Is(err,ErrStateConflict){t.Fatalf("revoked: %v",err)}
}
