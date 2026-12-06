//go:build linux

package fleet

import (
	"bytes"
	"crypto/tls"
	"sync"
	"time"
)

// AgentCertificateReloader reloads only a newer server leaf signed by the
// original pinned CA, for the original node/IP and existing local key.
// Root trust and request authorization remain unchanged during leaf reload.
// Invalid or partially written replacements cannot evict a valid leaf.
type AgentCertificateReloader struct {
	mu sync.Mutex
	dir string
	renewalDir string
	base Pairing
	current *tls.Certificate
	lastAttempt time.Time
	now func()time.Time
}

func NewAgentCertificateReloader(dir string,p Pairing,key []byte)(*AgentCertificateReloader,error){
	return NewAgentCertificateReloaderWithRenewal(dir,"",p,key)
}

func NewAgentCertificateReloaderWithRenewal(dir,renewalDir string,p Pairing,key []byte)(*AgentCertificateReloader,error){
	if renewalDir!="" {
		if renewalDir==dir{return nil,ErrInvalidCertificate}
		if err:=checkCADirectory(renewalDir);err!=nil{return nil,err}
	}
	now:=time.Now()
	if _,err:=p.validateStored(p.CAFingerprint,now);err!=nil{return nil,err}
	pair,err:=parseReloadCertificate(p.AgentCertificate,key)
	if err!=nil{return nil,err}
	return &AgentCertificateReloader{dir:dir,renewalDir:renewalDir,base:p,current:pair,now:time.Now},nil
}

func parseReloadCertificate(pem string,key []byte)(*tls.Certificate,error){
	pair,err:=tls.X509KeyPair([]byte(pem),key)
	if err!=nil{return nil,err}
	pair.Leaf,err=parseLeafCertificate([]byte(pem))
	if err!=nil{return nil,err}
	return &pair,nil
}

func (r *AgentCertificateReloader) reloadLocked(now time.Time)error{
	p,key,err:=LoadAgentPairingWithRenewal(r.dir,r.renewalDir,now)
	if err!=nil{return err}
	if p.NodeID!=r.base.NodeID||p.ControlPlaneID!=r.base.ControlPlaneID||p.Endpoint!=r.base.Endpoint||p.CAFingerprint!=r.base.CAFingerprint||p.CA!=r.base.CA{
		return ErrInvalidCertificate
	}
	next,err:=parseReloadCertificate(p.AgentCertificate,key)
	if err!=nil{return err}
	if bytes.Equal(next.Leaf.Raw,r.current.Leaf.Raw){return nil}
	if !next.Leaf.NotBefore.After(r.current.Leaf.NotBefore)||!next.Leaf.NotAfter.After(r.current.Leaf.NotAfter)||!samePublicKey(next.Leaf.PublicKey,r.current.Leaf.PublicKey){
		return ErrInvalidCertificate
	}
	r.current=next
	return nil
}

// GetCertificate is a tls.Config callback. Disk reads are bounded to one per
// second even under concurrent handshake load. The last valid certificate is
// retained on reload failure, but must never be presented after expiration.
func (r *AgentCertificateReloader) GetCertificate(_ *tls.ClientHelloInfo)(*tls.Certificate,error){
	r.mu.Lock()
	defer r.mu.Unlock()
	now:=r.now()
	if r.lastAttempt.IsZero()||now.Sub(r.lastAttempt)>=time.Second||now.Before(r.lastAttempt){
		r.lastAttempt=now
		_ = r.reloadLocked(now)
	}
	if now.Before(r.current.Leaf.NotBefore)||!now.Before(r.current.Leaf.NotAfter){return nil,ErrInvalidCertificate}
	return r.current,nil
}
