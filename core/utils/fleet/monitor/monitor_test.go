package monitor

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestSweepAndTimeoutPersistence(t *testing.T){
	db,err:=gorm.Open(sqlite.Open(filepath.Join(t.TempDir(),"fleet.db")),&gorm.Config{Logger:logger.Default.LogMode(logger.Silent)})
	if err!=nil{t.Fatal(err)}
	raw,err:=db.DB()
	if err!=nil{t.Fatal(err)}
	raw.SetMaxOpenConns(1)
	defer raw.Close()
	for _,migrate:=range []func(*gorm.DB)error{registry.Migrate,registry.MigrateCredentials,registry.MigrateManagement,registry.MigrateHealth}{
		if err:=migrate(db);err!=nil{t.Fatal(err)}
	}
	store:=registry.NewManagement(db)
	m:=Monitor{Store:store}
	ctx:=context.Background()
	create:=func(name,endpoint string)registry.Node{
		t.Helper()
		i,e:=store.Issue(ctx,"admin",name,endpoint,time.Minute)
		if e!=nil{t.Fatal(e)}
		_,csr,e:=fleet.GenerateAgentKeyAndCSR()
		if e!=nil{t.Fatal(e)}
		n,e:=store.Consume(ctx,"admin",i.Token,csr)
		if e!=nil{t.Fatal(e)}
		if e=store.Approve(ctx,"admin",n.ID,n.CSRFingerprint);e!=nil{t.Fatal(e)}
		n,e=store.Get(ctx,n.ID)
		if e!=nil{t.Fatal(e)}
		return n
	}
	a:=create("edge-a","https://10.0.0.2:9443")
	b:=create("edge-b","https://10.0.0.3:9443")
	if err=store.SetEnabled(ctx,"admin",b.ID,false);err!=nil{t.Fatal(err)}
	if err=m.Sweep(ctx);err!=nil{t.Fatal(err)}
	v,err:=store.Health(ctx,a.ID)
	if err!=nil||v.Connectivity!="unconfigured"{t.Fatalf("unconfigured: %+v %v",v,err)}
	v,err=store.Health(ctx,b.ID)
	if err!=nil||v.Connectivity!="disabled"||v.LastProbeAt!=nil{t.Fatalf("disabled: %+v %v",v,err)}
	v,err=m.probe(ctx,a,func(c context.Context,_ registry.Node)(fleet.Health,error){
		<-c.Done()
		return fleet.Health{},c.Err()
	},10*time.Millisecond)
	if !errors.Is(err,context.DeadlineExceeded)||v.Connectivity!="unreachable"||v.LastProbeAt==nil{
		t.Fatalf("timeout not persisted: %+v %v",v,err)
	}
	before:=v.LastProbeAt
	cancelled,cancel:=context.WithCancel(ctx)
	cancel()
	_,err=m.probe(cancelled,a,func(c context.Context,_ registry.Node)(fleet.Health,error){return fleet.Health{},c.Err()},time.Second)
	if !errors.Is(err,context.Canceled){t.Fatalf("cancel: %v",err)}
	v,err=store.Health(ctx,a.ID)
	if err!=nil||!v.LastProbeAt.Equal(*before){t.Fatalf("cancelled observation persisted: %+v %v",v,err)}
}
