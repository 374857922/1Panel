package registry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
)

func TestStagedAgentRotation(t *testing.T){
	s,db,csr:=setup(t)
	for _,migrate:=range []func(*gorm.DB)error{MigrateManagement,MigrateCredentials,MigrateCertificateRotations}{if err:=migrate(db);err!=nil{t.Fatal(err)}}
	m:=&Management{store:s}
	ctx:=context.Background()
	cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	now:=s.now()
	ca,err:=fleet.NewCertificateAuthority(cp,now,365*24*time.Hour);if err!=nil{t.Fatal(err)}
	i:=issue(t,s,"edge","https://10.0.0.2:9443")
	n,err:=s.Consume(ctx,i.Token,csr);if err!=nil{t.Fatal(err)}
	if err=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	if _,err=m.IssueCertificate(ctx,"admin",n.ID,cp,ca,24*time.Hour);err!=nil{t.Fatal(err)}
	old,err:=m.GetCertificate(ctx,n.ID);if err!=nil{t.Fatal(err)}
	s.now=func()time.Time{return now.Add(time.Minute)}
	v,err:=m.StageAgentRotation(ctx,"admin",n.ID,cp,ca,48*time.Hour,old.Fingerprint);if err!=nil{t.Fatal(err)}
	if v.Fingerprint==old.Fingerprint{t.Fatal("same candidate")}
	if err=m.AuthorizeAgentPeer(ctx,n.ID,old.Fingerprint);err!=nil{t.Fatal("old pin lost before activation",err)}
	if err=m.AuthorizeAgentPeer(ctx,n.ID,v.Fingerprint);err==nil{t.Fatal("candidate usable by normal proxy")}
	if err=m.AuthorizeStagedAgentProbe(ctx,n.ID,v.Fingerprint);err!=nil{t.Fatal(err)}
	if err=m.AuthorizeStagedAgentProbe(ctx,n.ID,old.Fingerprint);err==nil{t.Fatal("old pin passed candidate proof")}
	retry,err:=m.StageAgentRotation(ctx,"admin",n.ID,cp,ca,48*time.Hour,old.Fingerprint);if err!=nil||retry.Fingerprint!=v.Fingerprint{t.Fatal("candidate was replaced",err)}
	if err=m.SetEnabled(ctx,"admin",n.ID,false);err!=nil{t.Fatal(err)}
	if err=m.AuthorizeStagedAgentProbe(ctx,n.ID,v.Fingerprint);err==nil{t.Fatal("disabled node proof accepted")}
	if err=m.CommitAgentRotation(ctx,"admin",n.ID,old.Fingerprint,v.Fingerprint);!errors.Is(err,ErrStateConflict){t.Fatal("disabled node committed",err)}
	if err=m.SetEnabled(ctx,"admin",n.ID,true);err!=nil{t.Fatal(err)}
	if err=m.CommitAgentRotation(ctx,"admin",n.ID,old.Fingerprint,v.Fingerprint);err!=nil{t.Fatal(err)}
	if err=m.AuthorizeAgentPeer(ctx,n.ID,v.Fingerprint);err!=nil{t.Fatal("new pin rejected",err)}
	if err=m.AuthorizeAgentPeer(ctx,n.ID,old.Fingerprint);err==nil{t.Fatal("old pin retained")}
	if _,err=m.GetStagedAgentRotation(ctx,n.ID);!errors.Is(err,ErrNotFound){t.Fatal("candidate not cleared",err)}
}
