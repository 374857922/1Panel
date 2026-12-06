//go:build linux

package monitor

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func renewalTestListener(t *testing.T) net.Listener {
	t.Helper()
	addrs,err:=net.InterfaceAddrs()
	if err!=nil{t.Fatal(err)}
	for _,addr:=range addrs{
		p,e:=netip.ParsePrefix(addr.String())
		if e!=nil||!p.Addr().Is4()||!p.Addr().IsPrivate(){continue}
		if l,e:=net.Listen("tcp",net.JoinHostPort(p.Addr().String(),"0"));e==nil{return l}
	}
	t.Skip("private IPv4 listener unavailable")
	return nil
}

// Exercise the real TLS listener, the read-only candidate probe, the Core
// journal, and Agent state surviving a simulated restart. The second case
// models a lost renewal response after the target already saved its leaf.
func TestCertificateRenewalEndToEnd(t *testing.T){
	for _,alreadyInstalled:=range []bool{false,true}{
		name:="deliver"
		if alreadyInstalled{name="reconcile-lost-response"}
		t.Run(name,func(t *testing.T){
			listener:=renewalTestListener(t)
			defer listener.Close()
			endpoint,err:=fleet.ParseAgentEndpoint("https://"+listener.Addr().String())
			if err!=nil{t.Fatal(err)}
			now:=time.Now().UTC().Truncate(time.Second)
			cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
			ca,err:=fleet.NewCertificateAuthority(cp,now.Add(-48*time.Hour),365*24*time.Hour)
			if err!=nil{t.Fatal(err)}
			dir,state:=t.TempDir(),t.TempDir()
			for _,d:=range []string{dir,state}{if err=os.Chmod(d,0700);err!=nil{t.Fatal(err)}}
			csr,err:=fleet.InitAgentIdentity(dir)
			if err!=nil{t.Fatal(err)}
			db,err:=gorm.Open(sqlite.Open(filepath.Join(t.TempDir(),"fleet.db")),&gorm.Config{Logger:logger.Default.LogMode(logger.Silent)})
			if err!=nil{t.Fatal(err)}
			raw,err:=db.DB();if err!=nil{t.Fatal(err)}
			raw.SetMaxOpenConns(1)
			defer raw.Close()
			for _,migrate:=range []func(*gorm.DB)error{registry.Migrate,registry.MigrateCredentials,registry.MigrateManagement,registry.MigrateCertificateRotations}{
				if err=migrate(db);err!=nil{t.Fatal(err)}
			}
			store:=registry.NewManagement(db)
			ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second)
			defer cancel()
			i,err:=store.Issue(ctx,"admin","edge",endpoint.URL(),time.Minute);if err!=nil{t.Fatal(err)}
			node,err:=store.Consume(ctx,"admin",i.Token,csr);if err!=nil{t.Fatal(err)}
			if err=store.Approve(ctx,"admin",node.ID,node.CSRFingerprint);err!=nil{t.Fatal(err)}
			node,err=store.Get(ctx,node.ID);if err!=nil{t.Fatal(err)}
			old,err:=ca.IssueAgentCertificate(csr,cp,node.ID,endpoint.Address(),now.Add(-2*time.Hour),24*time.Hour);if err!=nil{t.Fatal(err)}
			fp,err:=fleet.CertificateFingerprint(old);if err!=nil{t.Fatal(err)}
			block,_:=pem.Decode(old);if block==nil{t.Fatal("missing old leaf")}
			leaf,err:=x509.ParseCertificate(block.Bytes);if err!=nil{t.Fatal(err)}
			if err=db.Create(&registry.AgentCredential{NodeID:node.ID,Fingerprint:fp,Certificate:old,NotBefore:leaf.NotBefore,NotAfter:leaf.NotAfter,CreatedAt:now.Add(-2*time.Hour)}).Error;err!=nil{t.Fatal(err)}
			clientCert,clientKey,err:=ca.IssueControlPlaneClientCertificate(cp,node.ID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
			rootFP,err:=fleet.CertificateFingerprint(ca.CertificatePEM());if err!=nil{t.Fatal(err)}
			p:=fleet.Pairing{ControlPlaneID:cp,NodeID:node.ID,Endpoint:endpoint.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(old),CoreCertificate:string(clientCert),CAFingerprint:rootFP}
			if err=fleet.InstallAgentPairing(dir,p,rootFP,now);err!=nil{t.Fatal(err)}
			_,key,err:=fleet.LoadAgentPairing(dir,now);if err!=nil{t.Fatal(err)}
			reloader,err:=fleet.NewAgentCertificateReloaderWithRenewal(dir,state,p,key);if err!=nil{t.Fatal(err)}
			if alreadyInstalled{
				staged,e:=store.StageAgentRotation(ctx,"admin",node.ID,cp,ca,90*24*time.Hour,fp);if e!=nil{t.Fatal(e)}
				if e=reloader.InstallRenewedLeaf(fleet.AgentLeafRenewal{PreviousFingerprint:fp,Certificate:string(staged.Certificate)});e!=nil{t.Fatal(e)}
				if e=store.AuthorizeAgentPeer(ctx,node.ID,staged.Fingerprint);e==nil{t.Fatal("unconfirmed candidate usable by normal proxy")}
			}
			check,err:=fleet.PinnedCoreAuthorizer(p);if err!=nil{t.Fatal(err)}
			cfg,err:=fleet.NewAgentTLSConfig(ca.CertificatePEM(),old,key,cp,node.ID,endpoint,check);if err!=nil{t.Fatal(err)}
			cfg.GetCertificate=reloader.GetCertificate
			cfg.Certificates=nil
			srv:=&http.Server{TLSConfig:cfg,Handler:fleet.WrapAgentLeafRenewal(p,check,fleet.HealthHandler(p,check),reloader),ReadHeaderTimeout:5*time.Second}
			done:=make(chan error,1)
			go func(){done<-srv.ServeTLS(listener,"","")}()
			defer func(){_ = srv.Close();if e:=<-done;e!=nil&&!errors.Is(e,http.ErrServerClosed){t.Error(e)}}()
			m:=Monitor{Store:store,LoadCA:func()(string,*fleet.CertificateAuthority,error){return cp,ca,nil},LoadClient:func(string,string,[]byte)([]byte,[]byte,error){return clientCert,clientKey,nil}}
			if err=m.RenewAgentCertificate(ctx,node);err!=nil{t.Fatal("renewal failed",err)}
			active,err:=store.GetCertificate(ctx,node.ID)
			if err!=nil||active.Fingerprint==fp{t.Fatal("new active pin missing",err)}
			if err=store.AuthorizeAgentPeer(ctx,node.ID,fp);err==nil{t.Fatal("old pin still authorized")}
			if _,err=store.GetStagedAgentRotation(ctx,node.ID);!errors.Is(err,registry.ErrNotFound){t.Fatal("staged record not cleared",err)}
			loaded,_,err:=fleet.LoadAgentPairingWithRenewal(dir,state,now.Add(48*time.Hour))
			if err!=nil||loaded.AgentCertificate!=string(active.Certificate){t.Fatal("restart lost renewed leaf",err)}
			c,err:=fleet.NewCoreHTTPClient(ca.CertificatePEM(),clientCert,clientKey,cp,node.ID,endpoint,store.AuthorizeAgentPeer);if err!=nil{t.Fatal(err)}
			defer c.CloseIdleConnections()
			if _,err=fleet.ProbeHealth(ctx,c,endpoint,node.ID);err!=nil{t.Fatal("normal mTLS failed after commit",err)}
			if err=m.RenewAgentCertificate(ctx,node);err!=nil{t.Fatal("not-due repeat failed",err)}
			again,err:=store.GetCertificate(ctx,node.ID)
			if err!=nil||again.Fingerprint!=active.Fingerprint{t.Fatal("not-due leaf rotated",err)}
		})
	}
}
