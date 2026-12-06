package fleet

import (
	"context"
	"testing"
	"time"
)

func TestAuthorizationLeaseGate(t *testing.T){
	now:=time.Now().UTC().Truncate(time.Second)
	ca,err:=NewCertificateAuthority(testControlPlaneID,now.Add(-48*time.Hour),365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	_,csr,err:=GenerateAgentKeyAndCSR();if err!=nil{t.Fatal(err)}
	ep,err:=ParseAgentEndpoint("https://10.0.0.2:9443");if err!=nil{t.Fatal(err)}
	leaf,err:=ca.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,ep.Address(),now,90*24*time.Hour);if err!=nil{t.Fatal(err)}
	client,_,err:=ca.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
	rootFP,err:=CertificateFingerprint(ca.CertificatePEM());if err!=nil{t.Fatal(err)}
	fp,err:=CertificateFingerprint(client);if err!=nil{t.Fatal(err)}
	p:=Pairing{ControlPlaneID:testControlPlaneID,NodeID:testNodeID,Endpoint:ep.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(leaf),CoreCertificate:string(client),CAFingerprint:rootFP}
	g,err:=NewAuthorizationLeaseGate(p);if err!=nil{t.Fatal(err)}
	g.now=func()time.Time{return now}
	ctx:=context.Background()
	if err=g.Authorize(ctx,testNodeID,fp);err==nil{t.Fatal("new gate starts open")}
	signed,err:=ca.IssueAuthorizationLease(testControlPlaneID,testNodeID,g.Challenge(),client,now);if err!=nil{t.Fatal(err)}
	tampered:=signed;tampered.Lease.ExpiresAt++
	if err=g.Accept(tampered,fp);err==nil{t.Fatal("tampered signature accepted")}
	if err=g.Accept(signed,rootFP);err==nil{t.Fatal("wrong TLS peer accepted")}
	if err=g.Accept(signed,fp);err!=nil{t.Fatal(err)}
	if err=g.Authorize(ctx,testNodeID,fp);err!=nil{t.Fatal(err)}
	if err=g.Authorize(ctx,testOtherNodeID,fp);err==nil{t.Fatal("cross-node authorization")}
	restart,err:=NewAuthorizationLeaseGate(p);if err!=nil{t.Fatal(err)}
	if err=restart.Accept(signed,fp);err==nil{t.Fatal("prior boot grant accepted")}
	now=now.Add(time.Minute)
	next,_,err:=ca.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
	nextFP,err:=CertificateFingerprint(next);if err!=nil{t.Fatal(err)}
	renewed,err:=ca.IssueAuthorizationLease(testControlPlaneID,testNodeID,g.Challenge(),next,now);if err!=nil{t.Fatal(err)}
	if err=g.Accept(renewed,nextFP);err!=nil{t.Fatal(err)}
	if err=g.Authorize(ctx,testNodeID,fp);err==nil{t.Fatal("old client pin still allowed")}
	if err=g.Accept(signed,fp);err==nil{t.Fatal("superseded lease accepted")}
	now=now.Add(time.Minute)
	denial,err:=ca.IssueAuthorizationDenial(testControlPlaneID,testNodeID,g.Challenge(),next,now);if err!=nil{t.Fatal(err)}
	if err=g.Accept(denial,nextFP);err!=nil{t.Fatal(err)}
	if err=g.Authorize(ctx,testNodeID,nextFP);err==nil{t.Fatal("signed denial left management open")}
	if err=g.Accept(renewed,nextFP);err==nil{t.Fatal("stale grant bypassed denial")}
	now=now.Add(time.Minute)
	renewed,err=ca.IssueAuthorizationLease(testControlPlaneID,testNodeID,g.Challenge(),next,now);if err!=nil{t.Fatal(err)}
	if err=g.Accept(renewed,nextFP);err!=nil{t.Fatal("later grant rejected",err)}
	if err=g.Authorize(ctx,testNodeID,nextFP);err!=nil{t.Fatal("reenabled grant not authorized",err)}
	now=now.Add(4*time.Minute)
	if err=g.Accept(renewed,nextFP);err!=nil{t.Fatal("idempotent retry rejected",err)}
	now=now.Add(time.Minute)
	if err=g.Authorize(ctx,testNodeID,nextFP);err==nil{t.Fatal("expired grant accepted")}
	if err=g.Accept(renewed,nextFP);err==nil{t.Fatal("expired grant replay accepted")}
}
