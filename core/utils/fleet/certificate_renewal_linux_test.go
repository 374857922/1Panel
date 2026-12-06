//go:build linux

package fleet

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUnattendedRenewalStorage(t *testing.T){
	now:=time.Now().UTC().Truncate(time.Second)
	dir,state:=t.TempDir(),t.TempDir()
	for _,d:=range []string{dir,state}{if err:=os.Chmod(d,0700);err!=nil{t.Fatal(err)}}
	ca,err:=NewCertificateAuthority(testControlPlaneID,now.Add(-48*time.Hour),365*24*time.Hour);if err!=nil{t.Fatal(err)}
	csr,err:=InitAgentIdentity(dir);if err!=nil{t.Fatal(err)}
	ep,err:=ParseAgentEndpoint("https://10.0.0.2:9443");if err!=nil{t.Fatal(err)}
	old,err:=ca.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,ep.Address(),now.Add(-time.Hour),24*time.Hour);if err!=nil{t.Fatal(err)}
	client,_,err:=ca.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,now,24*time.Hour);if err!=nil{t.Fatal(err)}
	fp,err:=CertificateFingerprint(ca.CertificatePEM());if err!=nil{t.Fatal(err)}
	p:=Pairing{ControlPlaneID:testControlPlaneID,NodeID:testNodeID,Endpoint:ep.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(old),CoreCertificate:string(client),CAFingerprint:fp}
	if err=InstallAgentPairing(dir,p,fp,now);err!=nil{t.Fatal(err)}
	_,key,err:=LoadAgentPairing(dir,now);if err!=nil{t.Fatal(err)}
	r,err:=NewAgentCertificateReloaderWithRenewal(dir,state,p,key);if err!=nil{t.Fatal(err)}
	r.now=func()time.Time{return now}
	oldFP,err:=CertificateFingerprint(old);if err!=nil{t.Fatal(err)}
	next,err:=ca.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,ep.Address(),now,90*24*time.Hour);if err!=nil{t.Fatal(err)}
	req:=AgentLeafRenewal{PreviousFingerprint:oldFP,Certificate:string(next)}
	check,err:=PinnedCoreAuthorizer(p);if err!=nil{t.Fatal(err)}
	handler:=WrapAgentLeafRenewal(p,check,http.NotFoundHandler(),r)
	w:=httptest.NewRecorder()
	handler.ServeHTTP(w,httptest.NewRequest(http.MethodPost,AgentLeafRenewalPath,bytes.NewReader([]byte("{}"))))
	if w.Code!=http.StatusForbidden{t.Fatal("unauthenticated renewal allowed",w.Code)}
	bad:=req;bad.PreviousFingerprint=fp
	if err=r.InstallRenewedLeaf(bad);err==nil{t.Fatal("wrong previous pin accepted")}
	if _,err=os.Stat(filepath.Join(state,renewedLeafFile));!os.IsNotExist(err){t.Fatal("rejected update wrote state")}
	if err=r.InstallRenewedLeaf(req);err!=nil{t.Fatal(err)}
	if err=r.InstallRenewedLeaf(req);err!=nil{t.Fatal("idempotent retry failed",err)}
	base,_,err:=LoadAgentPairing(dir,now);if err!=nil||base.AgentCertificate!=string(old){t.Fatal("original pairing changed",err)}
	got,err:=r.GetCertificate(nil);if err!=nil{t.Fatal(err)}
	nextFP,err:=CertificateFingerprint(next);if err!=nil{t.Fatal(err)}
	gotFP,err:=CertificateFingerprint(leafPEM(got.Leaf));if err!=nil||gotFP!=nextFP{t.Fatal("new certificate not active",err)}
	// Restart remains possible after both original Agent and Core leaves expired.
	now=now.Add(48*time.Hour)
	loaded,_,err:=LoadAgentPairingWithRenewal(dir,state,now)
	if err!=nil||loaded.AgentCertificate!=string(next){t.Fatal("renewal not durable",err)}
	if err=r.InstallRenewedLeaf(AgentLeafRenewal{PreviousFingerprint:nextFP,Certificate:string(old)});err==nil{t.Fatal("old certificate replay accepted")}
}
