//go:build linux

package monitor

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestAuthorizationLeaseOverMTLS(t *testing.T){
	listener:=renewalTestListener(t)
	defer listener.Close()
	ep,err:=fleet.ParseAgentEndpoint("https://"+listener.Addr().String());if err!=nil{t.Fatal(err)}
	now:=time.Now().UTC().Truncate(time.Second)
	cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	ca,err:=fleet.NewCertificateAuthority(cp,now.Add(-48*time.Hour),365*24*time.Hour);if err!=nil{t.Fatal(err)}
	key,csr,err:=fleet.GenerateAgentKeyAndCSR();if err!=nil{t.Fatal(err)}
	db,err:=gorm.Open(sqlite.Open(filepath.Join(t.TempDir(),"lease.db")),&gorm.Config{Logger:logger.Default.LogMode(logger.Silent)});if err!=nil{t.Fatal(err)}
	raw,err:=db.DB();if err!=nil{t.Fatal(err)}
	raw.SetMaxOpenConns(1);defer raw.Close()
	for _,migrate:=range []func(*gorm.DB)error{registry.Migrate,registry.MigrateCredentials,registry.MigrateManagement}{if err=migrate(db);err!=nil{t.Fatal(err)}}
	store:=registry.NewManagement(db)
	ctx,cancel:=context.WithTimeout(context.Background(),25*time.Second);defer cancel()
	i,err:=store.Issue(ctx,"admin","edge",ep.URL(),time.Minute);if err!=nil{t.Fatal(err)}
	n,err:=store.Consume(ctx,"admin",i.Token,csr);if err!=nil{t.Fatal(err)}
	if err=store.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	n,err=store.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	leaf,err:=store.IssueCertificate(ctx,"admin",n.ID,cp,ca,90*24*time.Hour);if err!=nil{t.Fatal(err)}
	leafFP,err:=fleet.CertificateFingerprint(leaf);if err!=nil{t.Fatal(err)}
	clientCert,clientKey,err:=ca.IssueControlPlaneClientCertificate(cp,n.ID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
	rootFP,err:=fleet.CertificateFingerprint(ca.CertificatePEM());if err!=nil{t.Fatal(err)}
	p:=fleet.Pairing{ControlPlaneID:cp,NodeID:n.ID,Endpoint:ep.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(leaf),CoreCertificate:string(clientCert),CAFingerprint:rootFP}
	base,err:=fleet.PinnedCoreAuthorizer(p);if err!=nil{t.Fatal(err)}
	gate,err:=fleet.NewAuthorizationLeaseGate(p);if err!=nil{t.Fatal(err)}
	cfg,err:=fleet.NewAgentTLSConfig(ca.CertificatePEM(),leaf,key,cp,n.ID,ep,base);if err!=nil{t.Fatal(err)}
	health:=fleet.HealthHandler(p,base)
	const managedPath="/test/managed"
	h:=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.URL.Path==fleet.HealthPath{health.ServeHTTP(w,r);return}
		if r.URL.Path==managedPath{w.WriteHeader(http.StatusNoContent);return}
		http.NotFound(w,r)
	})
	srv:=&http.Server{TLSConfig:cfg,Handler:fleet.WrapAuthorizationLeases(p,base,h,gate),ReadHeaderTimeout:5*time.Second}
	done:=make(chan error,1);go func(){done<-srv.ServeTLS(listener,"","")}()
	defer func(){_ = srv.Close();if e:=<-done;e!=nil&&!errors.Is(e,http.ErrServerClosed){t.Error(e)}}()
	// Simulate a copied client credential. It deliberately does NOT consult
	// registry state, so the Agent itself must deny it after revocation.
	direct,err:=fleet.NewCoreHTTPClient(ca.CertificatePEM(),clientCert,clientKey,cp,n.ID,ep,func(_ context.Context,id,fp string)error{
		if id!=n.ID||fp!=leafFP{return fleet.ErrPeerDenied};return nil
	});if err!=nil{t.Fatal(err)}
	defer direct.CloseIdleConnections()
	status:=func(want int){
		t.Helper()
		req,e:=http.NewRequestWithContext(ctx,http.MethodPost,ep.URL()+managedPath,nil);if e!=nil{t.Fatal(e)}
		resp,e:=direct.Do(req);if e!=nil{t.Fatal(e)}
		resp.Body.Close()
		if resp.StatusCode!=want{t.Fatalf("management status %d want %d",resp.StatusCode,want)}
	}
	status(http.StatusForbidden)
	if _,err=fleet.ProbeHealth(ctx,direct,ep,n.ID);err!=nil{t.Fatal("bootstrap health blocked",err)}
	load:=func(string,string,[]byte)([]byte,[]byte,error){return clientCert,clientKey,nil}
	m:=Monitor{Store:store,LoadCA:func()(string,*fleet.CertificateAuthority,error){return cp,ca,nil},LoadClient:load,LoadRevocationClient:load}
	if err=m.RefreshAuthorizationLease(ctx,n);err!=nil{t.Fatal(err)}
	status(http.StatusNoContent)
	challenge,err:=fleet.FetchAuthorizationLeaseChallenge(ctx,direct,ep);if err!=nil{t.Fatal(err)}
	stale,err:=ca.IssueAuthorizationLease(cp,n.ID,challenge,clientCert,time.Now());if err!=nil{t.Fatal(err)}
	if err=store.SetEnabled(ctx,"admin",n.ID,false);err!=nil{t.Fatal(err)}
	disabled,err:=store.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	if err=m.RefreshAuthorizationLease(ctx,disabled);err==nil{t.Fatal("disabled node received a grant")}
	if err=store.AuthorizeAgentPeer(ctx,n.ID,leafFP);err==nil{t.Fatal("normal pin authorized disabled node")}
	if err=m.PushAuthorizationDenial(ctx,disabled);err!=nil{t.Fatal(err)}
	status(http.StatusForbidden)
	if err=fleet.SendAuthorizationLease(ctx,direct,ep,stale);err==nil{t.Fatal("old grant bypassed denial")}
	if err=store.SetEnabled(ctx,"admin",n.ID,true);err!=nil{t.Fatal(err)}
	n,err=store.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	if err=m.RefreshAuthorizationLease(ctx,n);err!=nil{t.Fatal(err)}
	status(http.StatusNoContent)
	if err=store.Revoke(ctx,"admin",n.ID);err!=nil{t.Fatal(err)}
	revoked,err:=store.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	if err=m.PushAuthorizationDenial(ctx,revoked);err!=nil{t.Fatal(err)}
	status(http.StatusForbidden)
	if err=m.RefreshAuthorizationLease(ctx,revoked);err==nil{t.Fatal("revoked node received a grant")}
}
