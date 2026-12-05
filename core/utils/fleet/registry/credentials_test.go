package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

func TestCredentialLifecycle(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateCredentials(db);err!=nil{t.Fatal(err)}
	if err:=MigrateCredentials(db);err!=nil{t.Fatal(err)}
	ctx:=context.Background()
	cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	ca,err:=fleet.NewCertificateAuthority(cp,s.now(),5*365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	i:=issue(t,s,"edge","https://10.0.0.2:9443")
	n,err:=s.Consume(ctx,i.Token,csr)
	if err!=nil{t.Fatal(err)}
	if _,err:=s.IssueAgentCredential(ctx,n.ID,cp,ca,24*time.Hour);!errors.Is(err,ErrStateConflict){t.Fatalf("pending issuance: %v",err)}
	if err:=s.Approve(ctx,n.ID,n.CSRFingerprint,"admin");err!=nil{t.Fatal(err)}
	type outcome struct{cert []byte;err error}
	results:=make(chan outcome,8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func(){defer wg.Done();c,e:=s.IssueAgentCredential(ctx,n.ID,cp,ca,24*time.Hour);results<-outcome{c,e}}()
	}
	wg.Wait();close(results)
	count:=0
	var fp string
	for r:=range results{
		if r.err!=nil{if !errors.Is(r.err,ErrStateConflict){t.Fatal(r.err)};continue}
		count++
		b,_:=pem.Decode(r.cert)
		if b==nil{t.Fatal("bad certificate")}
		sum:=sha256.Sum256(b.Bytes);fp=hex.EncodeToString(sum[:])
	}
	if count!=1{t.Fatalf("issuance count: %d",count)}
	if err:=s.AuthorizeAgentPeer(ctx,n.ID,fp);err!=nil{t.Fatal(err)}
	if err:=s.AuthorizeAgentPeer(ctx,"b1b2c3d4-e5f6-4789-8abc-0123456789ab",fp);err==nil{t.Fatal("cross-node fingerprint accepted")}
	var cred AgentCredential
	if err:=db.First(&cred,"node_id = ?",n.ID).Error;err!=nil{t.Fatal(err)}
	now:=s.now()
	s.now=func()time.Time{return cred.NotAfter}
	if err:=s.AuthorizeAgentPeer(ctx,n.ID,fp);err==nil{t.Fatal("expired credential accepted")}
	s.now=func()time.Time{return now}
	if err:=s.Revoke(ctx,n.ID,"admin");err!=nil{t.Fatal(err)}
	if err:=s.AuthorizeAgentPeer(ctx,n.ID,fp);err==nil{t.Fatal("revoked node accepted")}
	if _,err:=s.IssueAgentCredential(ctx,n.ID,cp,ca,24*time.Hour);err==nil{t.Fatal("revoked node reissued")}
}

func TestCredentialRejectsAlteredCSR(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateCredentials(db);err!=nil{t.Fatal(err)}
	ctx:=context.Background()
	i:=issue(t,s,"edge","https://10.0.0.2:9443")
	n,err:=s.Consume(ctx,i.Token,csr)
	if err!=nil{t.Fatal(err)}
	if err:=s.Approve(ctx,n.ID,n.CSRFingerprint,"admin");err!=nil{t.Fatal(err)}
	_,other,err:=fleet.GenerateAgentKeyAndCSR()
	if err!=nil{t.Fatal(err)}
	if err:=db.Model(&Node{}).Where("id = ?",n.ID).Update("csr",other).Error;err!=nil{t.Fatal(err)}
	cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	ca,err:=fleet.NewCertificateAuthority(cp,s.now(),5*365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	if _,err:=s.IssueAgentCredential(ctx,n.ID,cp,ca,24*time.Hour);!errors.Is(err,ErrStateConflict){t.Fatalf("altered CSR: %v",err)}
}
