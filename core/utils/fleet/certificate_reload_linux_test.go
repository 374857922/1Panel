//go:build linux

package fleet

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentCertificateHotReload(t *testing.T){
	now:=time.Now().UTC().Truncate(time.Second)
	dir:=t.TempDir()
	if err:=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
	ca,err:=NewCertificateAuthority(testControlPlaneID,now.Add(-24*time.Hour),365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	csr,err:=InitAgentIdentity(dir);if err!=nil{t.Fatal(err)}
	ep,err:=ParseAgentEndpoint("https://10.0.0.2:9443");if err!=nil{t.Fatal(err)}
	old,err:=ca.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,ep.Address(),now.Add(-time.Hour),48*time.Hour);if err!=nil{t.Fatal(err)}
	client,_,err:=ca.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
	fp,err:=CertificateFingerprint(ca.CertificatePEM());if err!=nil{t.Fatal(err)}
	p:=Pairing{ControlPlaneID:testControlPlaneID,NodeID:testNodeID,Endpoint:ep.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(old),CoreCertificate:string(client),CAFingerprint:fp}
	if err=InstallAgentPairing(dir,p,fp,now);err!=nil{t.Fatal(err)}
	_,key,err:=LoadAgentPairing(dir,now);if err!=nil{t.Fatal(err)}
	r,err:=NewAgentCertificateReloader(dir,p,key);if err!=nil{t.Fatal(err)}
	r.now=func()time.Time{return now}
	initial,err:=r.GetCertificate(nil);if err!=nil{t.Fatal(err)}
	next,err:=ca.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,ep.Address(),now,90*24*time.Hour);if err!=nil{t.Fatal(err)}
	updated:=p;updated.AgentCertificate=string(next)
	if err=RotateAgentPairing(dir,updated,fp,now);err!=nil{t.Fatal(err)}
	now=now.Add(2*time.Second)
	got,err:=r.GetCertificate(nil)
	if err!=nil||bytes.Equal(got.Leaf.Raw,initial.Leaf.Raw){t.Fatal("new leaf not loaded",err)}
	want,err:=CertificateFingerprint(next);if err!=nil{t.Fatal(err)}
	actual,err:=CertificateFingerprint(leafPEM(got.Leaf));if err!=nil||actual!=want{t.Fatal("wrong leaf",err)}
	// Valid older certificate replay must not roll back the live certificate.
	if err=replaceFleetJSON(dir,"agent-pairing.json",savedPairing{Pairing:p,CAFingerprint:fp});err!=nil{t.Fatal(err)}
	now=now.Add(2*time.Second)
	replay,err:=r.GetCertificate(nil)
	if err!=nil||!bytes.Equal(replay.Leaf.Raw,got.Leaf.Raw){t.Fatal("older leaf restored",err)}
	if err=os.WriteFile(filepath.Join(dir,"agent-pairing.json"),[]byte("corrupt"),0600);err!=nil{t.Fatal(err)}
	now=now.Add(2*time.Second)
	fallback,err:=r.GetCertificate(nil)
	if err!=nil||!bytes.Equal(fallback.Leaf.Raw,got.Leaf.Raw){t.Fatal("invalid replacement evicted live leaf",err)}
	now=got.Leaf.NotAfter
	if _,err=r.GetCertificate(nil);err==nil{t.Fatal("expired cached certificate served")}
}
