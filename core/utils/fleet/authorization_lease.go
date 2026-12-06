package fleet

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

const AuthorizationLeasePath = "/fleet/v1/authorization/lease"
const AuthorizationLeaseTTL = 5*time.Minute
const leaseClockTolerance = 30*time.Second
const leaseSignatureDomain = "1Panel-Fleet-Authorization-Lease-v1\x00"

// The signature binds the current Core client leaf, Agent boot challenge,
// node and control plane IDs. No private key is transferred.
type AuthorizationLease struct {
	ControlPlaneID string `json:"controlPlaneId"`
	NodeID string `json:"nodeId"`
	ClientFingerprint string `json:"clientFingerprint"`
	Challenge string `json:"challenge"`
	IssuedAt int64 `json:"issuedAt"`
	ExpiresAt int64 `json:"expiresAt"`
	Denied bool `json:"denied"`
}
type SignedAuthorizationLease struct {
	Lease AuthorizationLease `json:"lease"`
	Signature []byte `json:"signature"`
}
type AuthorizationLeaseChallenge struct {
	Challenge string `json:"challenge"`
}
var ErrAuthorizationLeaseUnavailable = errors.New("Fleet authorization lease unavailable")

func validLeaseHex(value string)bool{
	b,err:=hex.DecodeString(value)
	return err==nil&&len(b)==32&&hex.EncodeToString(b)==value
}
func leaseDigest(v AuthorizationLease)([32]byte,error){
	if !isFleetUUID(v.ControlPlaneID)||!isFleetUUID(v.NodeID)||!validLeaseHex(v.ClientFingerprint)||!validLeaseHex(v.Challenge)||v.IssuedAt<=0||v.ExpiresAt<=v.IssuedAt||v.ExpiresAt-v.IssuedAt>int64(AuthorizationLeaseTTL){
		return [32]byte{},ErrPeerDenied
	}
	b,err:=json.Marshal(v)
	if err!=nil{return [32]byte{},err}
	return sha256.Sum256(append([]byte(leaseSignatureDomain),b...)),nil
}

// IssueAuthorizationLease must only be called by the Core's trusted issuer
// after checking live registry approval and the registered Agent pin.
func (ca *CertificateAuthority) IssueAuthorizationLease(cp,node,challenge string,clientPEM []byte,now time.Time)(SignedAuthorizationLease,error){
	return ca.issueAuthorizationLease(cp,node,challenge,clientPEM,now,false)
}

// IssueAuthorizationDenial signs a fail-closed policy update. It does not
// authorize any operation, even with a valid client key.
func (ca *CertificateAuthority) IssueAuthorizationDenial(cp,node,challenge string,clientPEM []byte,now time.Time)(SignedAuthorizationLease,error){
	return ca.issueAuthorizationLease(cp,node,challenge,clientPEM,now,true)
}

func (ca *CertificateAuthority) issueAuthorizationLease(cp,node,challenge string,clientPEM []byte,now time.Time,denied bool)(SignedAuthorizationLease,error){
	var out SignedAuthorizationLease
	if ca==nil||ca.certificate==nil||ca.privateKey==nil||ca.certificate.Subject.CommonName!="1Panel Fleet CA "+cp||now.IsZero(){return out,ErrInvalidCA}
	if err:=VerifyControlPlaneClientCertificate(clientPEM,ca.CertificatePEM(),cp,node,now);err!=nil{return out,err}
	cert,err:=parseLeafCertificate(clientPEM)
	if err!=nil{return out,err}
	fp,err:=CertificateFingerprint(clientPEM)
	if err!=nil{return out,err}
	exp:=now.Add(AuthorizationLeaseTTL)
	if cert.NotAfter.Before(exp){exp=cert.NotAfter}
	if ca.certificate.NotAfter.Before(exp){exp=ca.certificate.NotAfter}
	if !exp.After(now){return out,ErrPeerDenied}
	out.Lease=AuthorizationLease{ControlPlaneID:cp,NodeID:node,ClientFingerprint:fp,Challenge:challenge,IssuedAt:now.UnixNano(),ExpiresAt:exp.UnixNano(),Denied:denied}
	digest,err:=leaseDigest(out.Lease)
	if err!=nil{return SignedAuthorizationLease{},err}
	out.Signature,err=ecdsa.SignASN1(rand.Reader,ca.privateKey,digest[:])
	return out,err
}

// AuthorizationLeaseGate starts closed on every process start. A fresh random
// challenge prevents replay of a lease captured before an Agent restart.
// The deadline also uses the local monotonic clock where available.
type AuthorizationLeaseGate struct {
	mu sync.Mutex
	cp,node,challenge string
	root *ecdsa.PublicKey
	current AuthorizationLease
	deadline time.Time
	now func()time.Time
}
func NewAuthorizationLeaseGate(p Pairing)(*AuthorizationLeaseGate,error){
	if _,err:=p.validateStored(p.CAFingerprint,time.Now());err!=nil{return nil,err}
	root,err:=parseLeafCertificate([]byte(p.CA))
	if err!=nil{return nil,err}
	pub,ok:=root.PublicKey.(*ecdsa.PublicKey)
	if !ok{return nil,ErrInvalidCA}
	var nonce [32]byte
	if _,err=rand.Read(nonce[:]);err!=nil{return nil,err}
	return &AuthorizationLeaseGate{cp:p.ControlPlaneID,node:p.NodeID,challenge:hex.EncodeToString(nonce[:]),root:pub,now:time.Now},nil
}
func (g *AuthorizationLeaseGate) Challenge()string{return g.challenge}

// Accept verifies both the CA signature and the fingerprint of the actual
// authenticated TLS client. A superseded lease cannot restore an old pin.
func(g *AuthorizationLeaseGate) Accept(v SignedAuthorizationLease,presented string)error{
	l:=v.Lease
	digest,err:=leaseDigest(l)
	if err!=nil||l.ControlPlaneID!=g.cp||l.NodeID!=g.node||l.Challenge!=g.challenge||l.ClientFingerprint!=presented||len(v.Signature)>128||!ecdsa.VerifyASN1(g.root,digest[:],v.Signature){return ErrPeerDenied}
	g.mu.Lock()
	defer g.mu.Unlock()
	now:=g.now()
	issued,expires:=time.Unix(0,l.IssuedAt),time.Unix(0,l.ExpiresAt)
	if issued.After(now.Add(leaseClockTolerance))||issued.Before(now.Add(-AuthorizationLeaseTTL-leaseClockTolerance))||!now.Before(expires){return ErrPeerDenied}
	if l.IssuedAt<g.current.IssuedAt{return ErrPeerDenied}
	if l.IssuedAt==g.current.IssuedAt{
		if l==g.current&&now.Before(g.deadline){return nil}
		return ErrPeerDenied
	}
	remaining:=expires.Sub(now)
	if remaining>AuthorizationLeaseTTL{remaining=AuthorizationLeaseTTL}
	g.current=l
	g.deadline=now.Add(remaining)
	return nil
}
func(g *AuthorizationLeaseGate) Authorize(ctx context.Context,node,fp string)error{
	if ctx.Err()!=nil||node!=g.node{return ErrPeerDenied}
	g.mu.Lock()
	defer g.mu.Unlock()
	now:=g.now()
	if g.current.Denied||g.current.ClientFingerprint!=fp||!now.Before(g.deadline)||now.UnixNano()>=g.current.ExpiresAt{return ErrPeerDenied}
	return nil
}

// WrapAuthorizationLeases makes the narrow lease endpoint reachable with the
// original pinned mTLS identity, but guards every management route with a
// current lease. Health remains read-only for bootstrap/candidate proof.
// Existing GuardAgentRequests also checks cancellation every five seconds.
func WrapAuthorizationLeases(p Pairing,base PeerAuthorizer,next http.Handler,g *AuthorizationLeaseGate)http.Handler{
	if g==nil{return next}
	managed:=GuardAgentRequests(next,[]byte(p.CA),p.ControlPlaneID,p.NodeID,func(ctx context.Context,node,fp string)error{
		if base==nil{return ErrPeerDenied}
		if err:=base(ctx,node,fp);err!=nil{return err}
		return g.Authorize(ctx,node,fp)
	})
	lease:=GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		w.Header().Set("Cache-Control","no-store")
		if r.URL.RawPath!=""||r.URL.RawQuery!=""||r.Header.Get("Upgrade")!=""{http.NotFound(w,r);return}
		switch r.Method{
		case http.MethodGet:
			if r.ContentLength!=0||len(r.TransferEncoding)!=0{http.NotFound(w,r);return}
			w.Header().Set("Content-Type","application/json")
			_ = json.NewEncoder(w).Encode(AuthorizationLeaseChallenge{Challenge:g.Challenge()})
		case http.MethodPost:
			var input SignedAuthorizationLease
			dec:=json.NewDecoder(http.MaxBytesReader(w,r.Body,4096))
			dec.DisallowUnknownFields()
			if err:=dec.Decode(&input);err!=nil{http.Error(w,"invalid lease",400);return}
			var extra any
			if err:=dec.Decode(&extra);!errors.Is(err,io.EOF){http.Error(w,"invalid lease",400);return}
			leaf:=peerLeaf(*r.TLS)
			if leaf==nil||r.Context().Err()!=nil{http.Error(w,"lease denied",403);return}
			fp,err:=CertificateFingerprint(leafPEM(leaf))
			if err!=nil||g.Accept(input,fp)!=nil{http.Error(w,"lease denied",403);return}
			w.WriteHeader(http.StatusNoContent)
		default:http.NotFound(w,r)
		}
	}),[]byte(p.CA),p.ControlPlaneID,p.NodeID,base)
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		switch r.URL.Path{
		case AuthorizationLeasePath:lease.ServeHTTP(w,r)
		case HealthPath:
			// The underlying health handler performs its own pinned mTLS
			// checks and enforces exact GET/no body/no query semantics.
			next.ServeHTTP(w,r)
		default:managed.ServeHTTP(w,r)
		}
	})
}

func FetchAuthorizationLeaseChallenge(ctx context.Context,client *http.Client,ep AgentEndpoint)(string,error){
	if client==nil||ep.URL()==""{return "",ErrInvalidAgentEndpoint}
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,ep.URL()+AuthorizationLeasePath,nil)
	if err!=nil{return "",err}
	resp,err:=client.Do(req)
	if err!=nil{return "",err}
	defer resp.Body.Close()
	if resp.StatusCode!=http.StatusOK{return "",ErrAuthorizationLeaseUnavailable}
	data,err:=io.ReadAll(io.LimitReader(resp.Body,1025))
	if err!=nil||len(data)>1024{return "",ErrAuthorizationLeaseUnavailable}
	var out AuthorizationLeaseChallenge
	if json.Unmarshal(data,&out)!=nil||!validLeaseHex(out.Challenge){return "",ErrAuthorizationLeaseUnavailable}
	return out.Challenge,nil
}
func SendAuthorizationLease(ctx context.Context,client *http.Client,ep AgentEndpoint,v SignedAuthorizationLease)error{
	if client==nil||ep.URL()==""{return ErrInvalidAgentEndpoint}
	data,err:=json.Marshal(v)
	if err!=nil{return err}
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,ep.URL()+AuthorizationLeasePath,bytes.NewReader(data))
	if err!=nil{return err}
	req.Header.Set("Content-Type","application/json")
	resp,err:=client.Do(req)
	if err!=nil{return err}
	defer resp.Body.Close()
	if resp.StatusCode!=http.StatusNoContent{return ErrAuthorizationLeaseUnavailable}
	return nil
}
