package fleet

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"net/netip"
	"time"
)

const maxCAOverlap=30*24*time.Hour
const caTransitionDomain="1Panel-Fleet-CA-Transition-v1\x00"

// CATransition is a public, dual-signed handover statement. Its presence does
// not activate a new root. Both fingerprints must be verified independently.
type CATransition struct {
	Version int `json:"version"`
	ControlPlaneID string `json:"controlPlaneId"`
	OldFingerprint string `json:"oldFingerprint"`
	NewFingerprint string `json:"newFingerprint"`
	OldRoot string `json:"oldRoot"`
	NewRoot string `json:"newRoot"`
	StartsAt int64 `json:"startsAt"`
	EndsAt int64 `json:"endsAt"`
	OldSignature []byte `json:"oldSignature"`
	NewSignature []byte `json:"newSignature"`
}

func transitionDigest(v CATransition)([32]byte,error){
	v.OldSignature=nil
	v.NewSignature=nil
	b,err:=json.Marshal(v)
	if err!=nil{return [32]byte{},err}
	return sha256.Sum256(append([]byte(caTransitionDomain),b...)),nil
}

func transitionRoot(pem,cp,fp string,start,end time.Time)(*x509.Certificate,*ecdsa.PublicKey,error){
	if len(pem)==0||len(pem)>16<<10||!isFleetUUID(cp)||!validLeaseHex(fp){return nil,nil,ErrInvalidCA}
	root,err:=parseLeafCertificate([]byte(pem))
	if err!=nil||!root.IsCA||!root.BasicConstraintsValid||root.Subject.CommonName!="1Panel Fleet CA "+cp||root.CheckSignatureFrom(root)!=nil||root.KeyUsage&x509.KeyUsageCertSign==0||start.Before(root.NotBefore)||end.After(root.NotAfter){return nil,nil,ErrInvalidCA}
	pub,ok:=root.PublicKey.(*ecdsa.PublicKey)
	if !ok||pub.Curve!=elliptic.P256(){return nil,nil,ErrInvalidCA}
	actual,err:=CertificateFingerprint([]byte(pem))
	if err!=nil||actual!=fp{return nil,nil,ErrInvalidCA}
	return root,pub,nil
}

// PrepareCATransition requires two separately provisioned roots with the
// same control-plane identity and distinct keys. The overlap is bounded by
// both root lifetimes, and the signed object carries no private material.
func PrepareCATransition(old,next *CertificateAuthority,cp string,now time.Time,overlap time.Duration)(CATransition,error){
	var v CATransition
	if old==nil||next==nil||old.privateKey==nil||next.privateKey==nil||now.IsZero()||overlap<time.Hour||overlap>maxCAOverlap{return v,ErrInvalidCA}
	now=now.UTC().Truncate(time.Second)
	oldPEM,newPEM:=old.CertificatePEM(),next.CertificatePEM()
	oldFP,err:=CertificateFingerprint(oldPEM);if err!=nil{return v,err}
	newFP,err:=CertificateFingerprint(newPEM);if err!=nil{return v,err}
	v=CATransition{Version:1,ControlPlaneID:cp,OldFingerprint:oldFP,NewFingerprint:newFP,OldRoot:string(oldPEM),NewRoot:string(newPEM),StartsAt:now.Unix(),EndsAt:now.Add(overlap).Unix()}
	digest,err:=transitionDigest(v);if err!=nil{return CATransition{},err}
	v.OldSignature,err=ecdsa.SignASN1(rand.Reader,old.privateKey,digest[:]);if err!=nil{return CATransition{},err}
	v.NewSignature,err=ecdsa.SignASN1(rand.Reader,next.privateKey,digest[:]);if err!=nil{return CATransition{},err}
	if _,err=VerifyCATransition(v,cp,oldFP,newFP,now);err!=nil{return CATransition{},err}
	return v,nil
}

// CATransitionTrust is an immutable, explicitly verified trust view. The
// normal single-root verifier remains unchanged. The overlap view refuses
// all use outside its authorized window; retirement is a separate action.
type CATransitionTrust struct {
	cp string
	oldRoot,newRoot []byte
	start,end time.Time
}
func VerifyCATransition(v CATransition,cp,expectedOld,expectedNew string,now time.Time)(*CATransitionTrust,error){
	if v.Version!=1||v.ControlPlaneID!=cp||!isFleetUUID(cp)||expectedOld!=v.OldFingerprint||expectedNew!=v.NewFingerprint||expectedOld==expectedNew||now.IsZero()||v.StartsAt<=0||v.EndsAt<=v.StartsAt||v.EndsAt-v.StartsAt>int64(maxCAOverlap/time.Second)||len(v.OldSignature)==0||len(v.NewSignature)==0||len(v.OldSignature)>128||len(v.NewSignature)>128{return nil,ErrInvalidCA}
	start,end:=time.Unix(v.StartsAt,0),time.Unix(v.EndsAt,0)
	if now.Before(start)||!now.Before(end){return nil,ErrInvalidCA}
	oldCert,oldPub,err:=transitionRoot(v.OldRoot,cp,expectedOld,start,end)
	if err!=nil{return nil,err}
	nextCert,nextPub,err:=transitionRoot(v.NewRoot,cp,expectedNew,start,end)
	if err!=nil||samePublicKey(oldCert.PublicKey,nextCert.PublicKey)||!nextCert.NotAfter.After(oldCert.NotAfter){return nil,ErrInvalidCA}
	digest,err:=transitionDigest(v)
	if err!=nil||!ecdsa.VerifyASN1(oldPub,digest[:],v.OldSignature)||!ecdsa.VerifyASN1(nextPub,digest[:],v.NewSignature){return nil,ErrInvalidCA}
	return &CATransitionTrust{cp:cp,oldRoot:[]byte(v.OldRoot),newRoot:[]byte(v.NewRoot),start:start,end:end},nil
}
func(t *CATransitionTrust) validAt(now time.Time)bool{return t!=nil&&!now.Before(t.start)&&now.Before(t.end)}
func(t *CATransitionTrust) VerifyAgent(cert []byte,node string,address netip.Addr,now time.Time)error{
	if !t.validAt(now){return ErrInvalidCA}
	if VerifyAgentCertificate(cert,t.oldRoot,t.cp,node,address,now)==nil||VerifyAgentCertificate(cert,t.newRoot,t.cp,node,address,now)==nil{return nil}
	return ErrInvalidCertificate
}
func(t *CATransitionTrust) VerifyCore(cert []byte,node string,now time.Time)error{
	if !t.validAt(now){return ErrInvalidCA}
	if VerifyControlPlaneClientCertificate(cert,t.oldRoot,t.cp,node,now)==nil||VerifyControlPlaneClientCertificate(cert,t.newRoot,t.cp,node,now)==nil{return nil}
	return ErrInvalidCertificate
}
func(t *CATransitionTrust) rootPool(now time.Time)(*x509.CertPool,error){
	if !t.validAt(now){return nil,ErrInvalidCA}
	pool:=x509.NewCertPool()
	for _,raw:=range [][]byte{t.oldRoot,t.newRoot}{
		root,err:=parseLeafCertificate(raw);if err!=nil{return nil,err}
		pool.AddCert(root)
	}
	return pool,nil
}
