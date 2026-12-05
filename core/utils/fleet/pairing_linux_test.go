//go:build linux

package fleet

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPairingStorageAndHealth(t *testing.T){
	now:=time.Now().UTC().Add(-19*time.Hour).Truncate(time.Second)
	ca,err:=NewCertificateAuthority(testControlPlaneID,now,5*365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	core,agent:=t.TempDir(),t.TempDir()
	for _,dir:=range []string{core,agent}{if err=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}}
	csr,err:=InitAgentIdentity(agent)
	if err!=nil{t.Fatal(err)}
	if _,err=InitAgentIdentity(agent);!os.IsExist(err){t.Fatalf("overwrite: %v",err)}
	if got,e:=AgentCSR(agent);e!=nil||!bytes.Equal(got,csr){t.Fatalf("csr: %v",e)}
	// Use a real private address when available; no wildcard or public bind.
	var listener net.Listener
	addrs,_:=net.InterfaceAddrs()
	for _,a:=range addrs{
		prefix,e:=netip.ParsePrefix(a.String())
		if e!=nil||!prefix.Addr().Is4()||!prefix.Addr().IsPrivate(){continue}
		listener,e=net.Listen("tcp",net.JoinHostPort(prefix.Addr().String(),"0"))
		if e==nil{break}
	}
	target:="https://10.147.17.8:9443"
	if listener!=nil{defer listener.Close();target="https://"+listener.Addr().String()}
	endpoint,err:=ParseAgentEndpoint(target)
	if err!=nil{t.Fatal(err)}
	serverCert,err:=ca.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,endpoint.Address(),now,90*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	clientCert,err:=PrepareCoreClient(core,testControlPlaneID,testNodeID,ca,now)
	if err!=nil{t.Fatal(err)}
	pairNow:=now.Add(19*time.Hour)
	renewed,err:=PrepareCoreClient(core,testControlPlaneID,testNodeID,ca,pairNow)
	if err!=nil{t.Fatal(err)}
	if bytes.Equal(renewed,clientCert){t.Fatal("Core client certificate was not renewed near expiry")}
	clientCert=renewed
	again,err:=PrepareCoreClient(core,testControlPlaneID,testNodeID,ca,pairNow.Add(time.Hour))
	if err!=nil||!bytes.Equal(again,clientCert){t.Fatalf("renewed Core identity was not stable: %v",err)}
	p:=Pairing{ControlPlaneID:testControlPlaneID,NodeID:testNodeID,Endpoint:endpoint.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(serverCert),CoreCertificate:string(clientCert)}
	fp,err:=CertificateFingerprint(ca.CertificatePEM())
	if err!=nil{t.Fatal(err)}
	p.CAFingerprint=fp
	if err=InstallAgentPairing(agent,p,"wrong",now);err==nil{t.Fatal("wrong root pin accepted")}
	tampered:=p;tampered.CAFingerprint="0000000000000000000000000000000000000000000000000000000000000000"
	if _,err=tampered.Validate(fp,now);err==nil{t.Fatal("tampered CA fingerprint accepted")}
	wrongDir:=t.TempDir()
	if err=os.Chmod(wrongDir,0700);err!=nil{t.Fatal(err)}
	if _,err=InitAgentIdentity(wrongDir);err!=nil{t.Fatal(err)}
	if err=InstallAgentPairing(wrongDir,p,fp,pairNow);err==nil{t.Fatal("wrong local key accepted")}
	if err=InstallAgentPairing(agent,p,fp,pairNow);err!=nil{t.Fatal(err)}
	if err=InstallAgentPairing(agent,p,fp,pairNow);!os.IsExist(err){t.Fatalf("pair overwrite: %v",err)}
	got,key,err:=LoadAgentPairing(agent,pairNow)
	if err!=nil||got!=p{t.Fatalf("pair load: %v",err)}
	t.Run("rotate stored pairing", func(t *testing.T) {
		replacement, err := ca.IssueAgentCertificate(csr, testControlPlaneID, testNodeID, endpoint.Address(), pairNow, 90*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		next := p
		next.AgentCertificate = string(replacement)
		if err := RotateAgentPairing(agent, next, "wrong", pairNow); err == nil {
			t.Fatal("rotation accepted the wrong root fingerprint")
		}
		for range 2 {
			if err := RotateAgentPairing(agent, next, fp, pairNow); err != nil {
				t.Fatal(err)
			}
		}
		if err := RotateAgentPairing(agent, p, fp, pairNow); err == nil {
			t.Fatal("rotation allowed a rollback to the older leaf")
		}
		installed, _, err := LoadAgentPairing(agent, pairNow)
		if err != nil || installed != next {
			t.Fatalf("unexpected installed pairing: %v", err)
		}
	})
	check,err:=PinnedCoreAuthorizer(p)
	if err!=nil{t.Fatal(err)}
	if _,_,err=LoadAgentPairing(agent,pairNow.Add(26*time.Hour));err!=nil{t.Fatalf("expired Core certificate prevented Agent restart: %v",err)}
	cfg,err:=NewAgentTLSConfig([]byte(p.CA),serverCert,key,testControlPlaneID,testNodeID,endpoint,check)
	if err!=nil{t.Fatal(err)}
	_,clientKey,err:=LoadCoreClient(core,testControlPlaneID,testNodeID,ca.CertificatePEM(),pairNow)
	if err!=nil{t.Fatal(err)}
	serverFP,err:=CertificateFingerprint(serverCert)
	if err!=nil{t.Fatal(err)}
	client,err:=NewCoreHTTPClient(ca.CertificatePEM(),clientCert,clientKey,testControlPlaneID,testNodeID,endpoint,func(_ context.Context,id,fp string)error{
		if id!=testNodeID||fp!=serverFP{return ErrPeerDenied};return nil
	})
	if err!=nil{t.Fatal(err)}
	if listener!=nil{
		srv:=&http.Server{TLSConfig:cfg,Handler:HealthHandler(p,check),ReadHeaderTimeout:5*time.Second}
		done:=make(chan error,1)
		go func(){done<-srv.ServeTLS(listener,"","")}()
		defer func(){_ = srv.Close();<-done}()
		ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
		defer cancel()
		health,err:=ProbeHealth(ctx,client,endpoint,testNodeID)
		if err!=nil||health.NodeID!=testNodeID||health.CPUs<1{t.Fatalf("probe: %+v %v",health,err)}
		resp,err:=client.Get(endpoint.URL()+"/api/v2/hosts/terminal/local")
		if err!=nil{t.Fatal(err)}
		resp.Body.Close()
		if resp.StatusCode!=404{t.Fatal("unexpected privileged route")}
		// A different valid same-node client cert from the pinned CA must be accepted after renewal.
		rotatedCert,rotatedKey,err:=ca.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,pairNow,24*time.Hour)
		if err!=nil{t.Fatal(err)}
		rotated,err:=NewCoreHTTPClient(ca.CertificatePEM(),rotatedCert,rotatedKey,testControlPlaneID,testNodeID,endpoint,func(context.Context,string,string)error{return nil})
		if err!=nil{t.Fatal(err)}
		if _,err=ProbeHealth(ctx,rotated,endpoint,testNodeID);err!=nil{t.Fatalf("CA-signed same-node Core certificate rotation rejected: %v",err)}
	}else{t.Log("no private IPv4 address; socket probe not exercised")}
	if err=os.Chmod(filepath.Join(agent,"agent-identity.json"),0644);err!=nil{t.Fatal(err)}
	if _,_,err=LoadAgentPairing(agent,now);err==nil{t.Fatal("unsafe key permissions accepted")}
	if err=os.Remove(filepath.Join(core,"client-"+testNodeID+".json"));err!=nil{t.Fatal(err)}
	if err=os.Symlink("/dev/null",filepath.Join(core,"client-"+testNodeID+".json"));err!=nil{t.Fatal(err)}
	if _,err=PrepareCoreClient(core,testControlPlaneID,testNodeID,ca,now);err==nil||errors.Is(err,os.ErrNotExist){t.Fatalf("symlink unexpectedly accepted: %v",err)}
}
