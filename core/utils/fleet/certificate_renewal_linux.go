//go:build linux

package fleet

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"
)

const renewedLeafFile = "renewed-leaf.json"

type renewedLeaf struct {
	Certificate string `json:"certificate"`
}

// LoadAgentPairingWithRenewal keeps the installed pairing and private key in
// the original protected directory. The optional writable state directory
// contains ONLY a public leaf, never a CA, private key or authorization policy.
func LoadAgentPairingWithRenewal(dir,renewalDir string,now time.Time)(Pairing,[]byte,error){
	if renewalDir==""{return LoadAgentPairing(dir,now)}
	if renewalDir==dir{return Pairing{},nil,ErrInvalidCertificate}
	if err:=checkCADirectory(renewalDir);err!=nil{return Pairing{},nil,err}
	var saved savedPairing
	if err:=readFleetJSON(dir,"agent-pairing.json",&saved);err!=nil{return Pairing{},nil,err}
	p:=saved.Pairing
	if p.CAFingerprint!=""&&p.CAFingerprint!=saved.CAFingerprint{return Pairing{},nil,ErrInvalidCA}
	p.CAFingerprint=saved.CAFingerprint
	base,err:=parseLeafCertificate([]byte(p.AgentCertificate))
	if err!=nil{return Pairing{},nil,err}
	// Validate the original trust anchor and identity even if its old server
	// leaf has expired. Current validity is enforced after selecting a leaf.
	if _,err=p.validateStored(saved.CAFingerprint,base.NotBefore.Add(time.Second));err!=nil{return Pairing{},nil,err}
	id,err:=loadIdentity(dir)
	if err!=nil{return Pairing{},nil,err}
	if _,err=tls.X509KeyPair([]byte(p.AgentCertificate),[]byte(id.Key));err!=nil{return Pairing{},nil,ErrInvalidCertificate}
	var renewal renewedLeaf
	err=readFleetJSON(renewalDir,renewedLeafFile,&renewal)
	if err==nil{
		next,e:=parseLeafCertificate([]byte(renewal.Certificate))
		if e!=nil{return Pairing{},nil,e}
		if !samePublicKey(next.PublicKey,base.PublicKey){return Pairing{},nil,ErrInvalidCertificate}
		endpoint,e:=ParseAgentEndpoint(p.Endpoint)
		if e!=nil{return Pairing{},nil,e}
		// Verify even an older superseded leaf at its signed lifetime before
		// ignoring it. Never silently accept an unrelated/corrupt state file.
		if e=VerifyAgentCertificate([]byte(renewal.Certificate),[]byte(p.CA),p.ControlPlaneID,p.NodeID,endpoint.Address(),next.NotBefore.Add(time.Second));e!=nil{return Pairing{},nil,e}
		if next.NotBefore.After(base.NotBefore){
			if !next.NotAfter.After(base.NotAfter){return Pairing{},nil,ErrInvalidCertificate}
			p.AgentCertificate=renewal.Certificate
		}else if next.NotBefore.Equal(base.NotBefore)&&!bytes.Equal(next.Raw,base.Raw){
			return Pairing{},nil,ErrInvalidCertificate
		}
	}else if !os.IsNotExist(err){return Pairing{},nil,err}
	if _,err=p.validateStored(saved.CAFingerprint,now);err!=nil{return Pairing{},nil,err}
	if _,err=tls.X509KeyPair([]byte(p.AgentCertificate),[]byte(id.Key));err!=nil{return Pairing{},nil,ErrInvalidCertificate}
	return p,[]byte(id.Key),nil
}

// InstallRenewedLeaf is a narrow same-key, same-CA leaf replacement. It never
// modifies the original pairing or trust policy and rejects stale writes.
func (r *AgentCertificateReloader) InstallRenewedLeaf(req AgentLeafRenewal)error{
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.renewalDir==""||!req.Valid(){return ErrInvalidCertificate}
	now:=r.now()
	if err:=r.reloadLocked(now);err!=nil{return err}
	id,err:=loadIdentity(r.dir)
	if err!=nil{return err}
	next,err:=parseReloadCertificate(req.Certificate,[]byte(id.Key))
	if err!=nil{return err}
	ep,err:=ParseAgentEndpoint(r.base.Endpoint)
	if err!=nil{return err}
	if err=VerifyAgentCertificate([]byte(req.Certificate),[]byte(r.base.CA),r.base.ControlPlaneID,r.base.NodeID,ep.Address(),now);err!=nil{return err}
	if bytes.Equal(next.Leaf.Raw,r.current.Leaf.Raw){return nil}
	currentFP,err:=CertificateFingerprint(leafPEM(r.current.Leaf))
	if err!=nil||currentFP!=req.PreviousFingerprint||!next.Leaf.NotBefore.After(r.current.Leaf.NotBefore)||!next.Leaf.NotAfter.After(r.current.Leaf.NotAfter)||!samePublicKey(next.Leaf.PublicKey,r.current.Leaf.PublicKey){
		return ErrInvalidCertificate
	}
	record:=renewedLeaf{Certificate:req.Certificate}
	var existing renewedLeaf
	err=readFleetJSON(r.renewalDir,renewedLeafFile,&existing)
	switch {
	case os.IsNotExist(err):err=writeFleetJSON(r.renewalDir,renewedLeafFile,record)
	case err==nil:err=replaceFleetJSON(r.renewalDir,renewedLeafFile,record)
	}
	if err!=nil{return err}
	r.current=next
	r.lastAttempt=now
	return nil
}

// WrapAgentLeafRenewal adds one opt-in, mTLS-guarded endpoint. The existing
// generic native proxy cannot reach or redirect into this handler.
func WrapAgentLeafRenewal(p Pairing,check PeerAuthorizer,next http.Handler,r *AgentCertificateReloader)http.Handler{
	if r==nil||r.renewalDir==""{return next}
	renew:=GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,req *http.Request){
		w.Header().Set("Cache-Control","no-store")
		if req.URL.RawPath!=""||req.URL.RawQuery!=""||req.Header.Get("Upgrade")!=""{http.NotFound(w,req);return}
		switch req.Method{
		case http.MethodGet:
			if req.ContentLength!=0||len(req.TransferEncoding)!=0{http.NotFound(w,req);return}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			var input AgentLeafRenewal
			dec:=json.NewDecoder(http.MaxBytesReader(w,req.Body,32<<10))
			dec.DisallowUnknownFields()
			if err:=dec.Decode(&input);err!=nil||!input.Valid(){http.Error(w,"invalid renewal",400);return}
			var extra any
			if err:=dec.Decode(&extra);!errors.Is(err,io.EOF){http.Error(w,"invalid renewal",400);return}
			if req.Context().Err()!=nil{http.Error(w,"renewal canceled",409);return}
			if err:=r.InstallRenewedLeaf(input);err!=nil{http.Error(w,"renewal not confirmed",409);return}
			w.WriteHeader(http.StatusNoContent)
		default:http.NotFound(w,req)
		}
	}),[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)
	return http.HandlerFunc(func(w http.ResponseWriter,req *http.Request){
		if req.URL.Path==AgentLeafRenewalPath{renew.ServeHTTP(w,req);return}
		next.ServeHTTP(w,req)
	})
}
