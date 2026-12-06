package fleet

import (
	"crypto/tls"
	"net"
	"net/netip"
	"context"
	"testing"
	"time"
)

func TestCATransitionTrust(t *testing.T){
	now:=time.Now().UTC().Truncate(time.Second)
	old,err:=NewCertificateAuthority(testControlPlaneID,now.Add(-24*time.Hour),365*24*time.Hour);if err!=nil{t.Fatal(err)}
	next,err:=NewCertificateAuthority(testControlPlaneID,now,5*365*24*time.Hour);if err!=nil{t.Fatal(err)}
	v,err:=PrepareCATransition(old,next,testControlPlaneID,now,7*24*time.Hour);if err!=nil{t.Fatal(err)}
	trust,err:=VerifyCATransition(v,testControlPlaneID,v.OldFingerprint,v.NewFingerprint,now);if err!=nil{t.Fatal(err)}
	if _,err=VerifyCATransition(v,testControlPlaneID,v.NewFingerprint,v.OldFingerprint,now);err==nil{t.Fatal("reversed pins accepted")}
	bad:=v;bad.EndsAt++
	if _,err=VerifyCATransition(bad,testControlPlaneID,v.OldFingerprint,v.NewFingerprint,now);err==nil{t.Fatal("tampered window accepted")}
	bad=v;bad.NewSignature=nil
	if _,err=VerifyCATransition(bad,testControlPlaneID,v.OldFingerprint,v.NewFingerprint,now);err==nil{t.Fatal("missing new-root proof accepted")}
	if _,err=VerifyCATransition(v,testControlPlaneID,v.OldFingerprint,v.NewFingerprint,now.Add(7*24*time.Hour));err==nil{t.Fatal("expired transition accepted")}
	if _,err=PrepareCATransition(old,old,testControlPlaneID,now,time.Hour);err==nil{t.Fatal("same root accepted")}
	addr:=netip.MustParseAddr("10.0.0.2")
	_,csr,err:=GenerateAgentKeyAndCSR();if err!=nil{t.Fatal(err)}
	for _,ca:=range []*CertificateAuthority{old,next}{
		agent,err:=ca.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,addr,now,90*24*time.Hour);if err!=nil{t.Fatal(err)}
		client,_,err:=ca.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
		if err=trust.VerifyAgent(agent,testNodeID,addr,now);err!=nil{t.Fatal(err)}
		if err=trust.VerifyCore(client,testNodeID,now);err!=nil{t.Fatal(err)}
		if err=trust.VerifyAgent(agent,testOtherNodeID,addr,now);err==nil{t.Fatal("wrong node accepted")}
		if err=trust.VerifyCore(client,testOtherNodeID,now);err==nil{t.Fatal("wrong core identity accepted")}
		if err=trust.VerifyAgent(agent,testNodeID,addr,now.Add(7*24*time.Hour));err==nil{t.Fatal("transition deadline bypassed")}
	}
	third,err:=NewCertificateAuthority(testControlPlaneID,now,5*365*24*time.Hour);if err!=nil{t.Fatal(err)}
	foreign,_,err:=third.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
	if err=trust.VerifyCore(foreign,testNodeID,now);err==nil{t.Fatal("unapproved third root accepted")}
}

func TestCATransitionMTLS(t *testing.T){
	now:=time.Now().UTC().Truncate(time.Second)
	old,err:=NewCertificateAuthority(testControlPlaneID,now.Add(-24*time.Hour),365*24*time.Hour);if err!=nil{t.Fatal(err)}
	next,err:=NewCertificateAuthority(testControlPlaneID,now,5*365*24*time.Hour);if err!=nil{t.Fatal(err)}
	v,err:=PrepareCATransition(old,next,testControlPlaneID,now,time.Hour);if err!=nil{t.Fatal(err)}
	trust,err:=VerifyCATransition(v,testControlPlaneID,v.OldFingerprint,v.NewFingerprint,now);if err!=nil{t.Fatal(err)}
	ep,err:=ParseAgentEndpoint("https://10.0.0.2:9443");if err!=nil{t.Fatal(err)}
	agentKey,csr,err:=GenerateAgentKeyAndCSR();if err!=nil{t.Fatal(err)}
	serverCert,err:=next.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,ep.Address(),now,90*24*time.Hour);if err!=nil{t.Fatal(err)}
	clientCert,clientKey,err:=old.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
	sfp,err:=CertificateFingerprint(serverCert);if err!=nil{t.Fatal(err)}
	cfp,err:=CertificateFingerprint(clientCert);if err!=nil{t.Fatal(err)}
	allow:=func(expected string)PeerAuthorizer{return func(_ context.Context,id,fp string)error{if id!=testNodeID||fp!=expected{return ErrPeerDenied};return nil}}
	for _,deny:=range []bool{false,true}{
		check:=allow(sfp);if deny{check=allow(cfp)}
		clientCfg,err:=trust.NewCoreTLSConfig(clientCert,clientKey,testNodeID,ep,check);if err!=nil{t.Fatal(err)}
		serverCfg,err:=trust.NewAgentTLSConfig(serverCert,agentKey,testNodeID,ep,allow(cfp));if err!=nil{t.Fatal(err)}
		a,b:=net.Pipe()
		deadline:=time.Now().Add(3*time.Second)
		_ = a.SetDeadline(deadline);_ = b.SetDeadline(deadline)
		server,client:=tls.Server(a,serverCfg),tls.Client(b,clientCfg)
		done:=make(chan error,1);go func(){done<-server.Handshake()}()
		e:=client.Handshake()
		_ = a.Close();_ = b.Close()
		se:=<-done
		if !deny&&(e!=nil||se!=nil){t.Fatal("mixed-root mTLS failed",e,se)}
		if deny&&e==nil{t.Fatal("wrong registry pin accepted")}
	}
}
