package registry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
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
	alerts,err:=m.RecentHealthAlerts(ctx,0,10)
	if err!=nil||len(alerts)!=1||alerts[0].Action!="fleet.health.unreachable"{t.Fatalf("alerts %+v %v",alerts,err)}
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

func TestMetricHistoryAndRetention(t *testing.T){
	s,db,csr:=setup(t)
	for _,migrate:=range []func(*gorm.DB)error{MigrateCredentials,MigrateManagement,MigrateHealth}{if err:=migrate(db);err!=nil{t.Fatal(err)}}
	m:=&Management{store:s};ctx:=context.Background()
	inv:=issue(t,s,"metrics","https://10.0.0.8:9443")
	n,err:=s.Consume(ctx,inv.Token,csr);if err!=nil{t.Fatal(err)}
	if err=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	n,err=m.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	now:=s.now().UTC()
	cpu,mem,disk:=23.5,61.2,72.1
	h:=&fleet.Health{NodeID:n.ID,Protocol:fleet.ProtocolVersion,CPUs:4,Resources:&fleet.Resources{CPUPercent:&cpu,MemoryPercent:&mem,RootDiskPercent:&disk,MemoryTotal:1000,MemoryAvailable:388,RootDiskTotal:2000,RootDiskFree:558,NetworkBytesSent:12345,NetworkBytesRecv:67890}}
	if err=m.RecordProbe(ctx,n,now,"online",h,12);err!=nil{t.Fatal(err)}
	page,err:=m.ResourceInventory(ctx,"","",50)
	if err!=nil||len(page.Nodes)!=1||page.Nodes[0].Resources==nil||page.Nodes[0].CPUs!=4{t.Fatalf("inventory %+v %v",page,err)}
	s.now=func()time.Time{return now.Add(4*time.Minute)}
	page,err=m.ResourceInventory(ctx,"","",50)
	if err!=nil||len(page.Nodes)!=1||page.Nodes[0].Resources!=nil||page.Nodes[0].Connectivity!="stale"{t.Fatalf("stale inventory %+v %v",page,err)}
	s.now=func()time.Time{return now}
	items,err:=m.Metrics(ctx,n.ID,time.Time{},time.Time{},100)
	if err!=nil||len(items)!=1||items[0].CPUPercent==nil||*items[0].CPUPercent!=cpu||items[0].NetworkBytesRecv!=67890{t.Fatalf("metric history: %+v %v",items,err)}
	series,err:=m.MetricSeries(ctx,[]string{n.ID},1)
	if err!=nil||len(series.Nodes)!=1||len(series.Nodes[0].Buckets)!=1||series.Nodes[0].Buckets[0].CPU==nil||*series.Nodes[0].Buckets[0].CPU!=cpu||series.Nodes[0].Buckets[0].Epoch!=now.Unix()/300*300{t.Fatalf("series %+v %v",series,err)}
	if _,err=m.MetricSeries(ctx,[]string{n.ID,n.ID},1);!errors.Is(err,ErrInvalidInput){t.Fatalf("duplicate series %v",err)}
	if _,err=m.Metrics(ctx,n.ID,now.Add(-15*24*time.Hour),now,100);!errors.Is(err,ErrInvalidInput){t.Fatalf("retention window accepted: %v",err)}
	future:=now.Add(15*24*time.Hour);s.now=func()time.Time{return future}
	n,err=m.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	h2:=*h
	if err=m.RecordProbe(ctx,n,future,"online",&h2,12);err!=nil{t.Fatal(err)}
	var count int64
	if err=db.Model(&MetricSample{}).Where("node_id = ?",n.ID).Count(&count).Error;err!=nil||count!=1{t.Fatalf("retention purge count=%d err=%v",count,err)}
}

func TestHealthAlertsDeduplicateAndRecover(t *testing.T){
 s,db,csr:=setup(t)
 for _,migrate:=range []func(*gorm.DB)error{MigrateCredentials,MigrateManagement,MigrateHealth}{if err:=migrate(db);err!=nil{t.Fatal(err)}}
 m:=&Management{store:s};ctx:=context.Background()
 i:=issue(t,s,"alerts","https://10.0.0.12:9443")
 n,err:=s.Consume(ctx,i.Token,csr);if err!=nil{t.Fatal(err)}
 if err=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
 n,err=m.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
 now:=s.now().UTC()
 h:=&fleet.Health{NodeID:n.ID,Protocol:fleet.ProtocolVersion,CPUs:2}
 steps:=[]struct{state string;health *fleet.Health;event string}{
  {"online",h,""},{"unreachable",nil,"fleet.health.unreachable"},{"unreachable",nil,""},
  {"online",h,"fleet.health.recovered"},{"online",h,""},
 }
 for j,step:=range steps{
  event,err:=m.RecordProbeTransition(ctx,n,now.Add(time.Duration(j)*time.Second),step.state,step.health,0)
  if err!=nil||event!=step.event{t.Fatalf("step %d event=%q err=%v",j,event,err)}
 }
 alerts,err:=m.RecentHealthAlerts(ctx,0,1)
 if err!=nil||len(alerts)!=1||alerts[0].Action!="fleet.health.recovered"{t.Fatalf("latest %+v %v",alerts,err)}
 older,err:=m.RecentHealthAlerts(ctx,alerts[0].ID,10)
 if err!=nil||len(older)!=1||older[0].Action!="fleet.health.unreachable"{t.Fatalf("older %+v %v",older,err)}
}
