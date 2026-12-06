package registry

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestSSHEnrollmentCheckpointRecovery(t *testing.T){
	s,db,csr:=setup(t)
	for _,migrate:=range []func(*gorm.DB)error{MigrateManagement,MigrateSSHEnrollmentTransactions}{if err:=migrate(db);err!=nil{t.Fatal(err)}}
	m:=&Management{store:s}
	ctx:=context.Background()
	fp:="SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	begin:=func()(SSHEnrollmentTransaction,error){return m.BeginSSHEnrollment(ctx,"admin","edge","https://10.0.0.2:9443","10.0.0.2",22,fp)}
	v,err:=begin();if err!=nil{t.Fatal(err)}
	if _,err=begin();!errors.Is(err,ErrStateConflict){t.Fatal("duplicate open transaction accepted",err)}
	hash:="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err=m.RecordSSHBinaryIntent(ctx,"admin",v.ID,hash);err!=nil{t.Fatal(err)}
	m=NewManagement(db)
	pending,err:=m.SSHEnrollment(ctx,v.ID);if err!=nil||pending.FleetBinarySHA256!=hash{t.Fatal("intent not durable",err)}
	if err=m.AbandonSSHEnrollment(ctx,"admin",v.ID);!errors.Is(err,ErrStateConflict){t.Fatal("unresolved receipt abandoned",err)}
	if err=m.ClearSSHBinaryIntent(ctx,"admin",v.ID,"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa");!errors.Is(err,ErrStateConflict){t.Fatal("wrong hash cleared intent",err)}
	if err=m.AdvanceSSHEnrollment(ctx,"admin",v.ID,"native_ready","csr_ready");!errors.Is(err,ErrStateConflict){t.Fatal("out-of-order checkpoint accepted",err)}
	for _,step:=range [][2]string{{"prepared","native_ready"},{"native_ready","csr_ready"}}{
		if err=m.AdvanceSSHEnrollment(ctx,"admin",v.ID,step[0],step[1]);err!=nil{t.Fatal(err)}
	}
	i,err:=m.Issue(ctx,"admin",v.Name,v.Endpoint,time.Minute);if err!=nil{t.Fatal(err)}
	node,err:=m.ConsumeSSHEnrollment(ctx,"admin",v.ID,i.Token,csr);if err!=nil{t.Fatal(err)}
	m=NewManagement(db)
	got,err:=m.SSHEnrollment(ctx,v.ID)
	if err!=nil||got.NodeID!=node.ID||got.Phase!="registered"||got.State!="open"{t.Fatalf("checkpoint not durable: %+v %v",got,err)}
	if err=m.ClearSSHBinaryIntent(ctx,"admin",v.ID,hash);!errors.Is(err,ErrStateConflict){t.Fatal("registered artifact compensation allowed",err)}
	if err=m.AbandonSSHEnrollment(ctx,"admin",v.ID);!errors.Is(err,ErrStateConflict){t.Fatal("registered transaction abandoned",err)}
	for _,step:=range [][2]string{{"registered","certificate_ready"},{"certificate_ready","pairing_written"},{"pairing_written","service_started"},{"service_started","confirmed"}}{
		if err=m.AdvanceSSHEnrollment(ctx,"admin",v.ID,step[0],step[1]);err!=nil{t.Fatal(err)}
	}
	got,err=m.SSHEnrollment(ctx,v.ID)
	if err!=nil||got.State!="confirmed"{t.Fatal("confirmation not saved",err)}
}
