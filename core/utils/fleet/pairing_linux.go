//go:build linux

package fleet

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const maxPairingFile=256<<10
const coreClientCertificateValidity=24*time.Hour
const coreClientCertificateRenewBefore=6*time.Hour

type localIdentity struct{
	Key string `json:"key"`
	CSR string `json:"csr"`
}
type savedPairing struct{
	Pairing Pairing `json:"pairing"`
	CAFingerprint string `json:"caFingerprint"`
}
type coreIdentity struct{
	Certificate string `json:"certificate"`
	Key string `json:"key"`
}

// Use the same trusted-directory contract as CA storage. Each immutable file
// is published atomically, exclusively, and is never automatically replaced.
func writeFleetJSON(dir,name string,v any)error{
	if err:=checkCADirectory(dir);err!=nil{return err}
	data,err:=json.Marshal(v)
	if err!=nil{return err}
	if len(data)>maxPairingFile{return ErrInvalidCertificate}
	tmp,err:=os.CreateTemp(dir,".fleet-")
	if err!=nil{return err}
	defer os.Remove(tmp.Name())
	if _,err=tmp.Write(data);err!=nil{tmp.Close();return err}
	if err=tmp.Sync();err!=nil{tmp.Close();return err}
	if err=tmp.Close();err!=nil{return err}
	if err=os.Link(tmp.Name(),filepath.Join(dir,name));err!=nil{return err}
	d,err:=os.Open(dir)
	if err!=nil{return err}
	defer d.Close()
	return d.Sync()
}
// replaceFleetJSON atomically replaces an existing protected Fleet file.
// It refuses symlinks and unexpected ownership/permissions before publishing.
func replaceFleetJSON(dir,name string,v any)error{
	if err:=checkCADirectory(dir);err!=nil{return err}
	target:=filepath.Join(dir,name)
	st,err:=os.Lstat(target)
	if err!=nil{return err}
	if !st.Mode().IsRegular()||st.Mode().Perm()!=0600||!ownedByProcess(st){return ErrInvalidCertificate}
	data,err:=json.Marshal(v)
	if err!=nil{return err}
	if len(data)>maxPairingFile{return ErrInvalidCertificate}
	tmp,err:=os.CreateTemp(dir,".fleet-replace-")
	if err!=nil{return err}
	defer os.Remove(tmp.Name())
	if err=tmp.Chmod(0600);err!=nil{tmp.Close();return err}
	if _,err=tmp.Write(data);err!=nil{tmp.Close();return err}
	if err=tmp.Sync();err!=nil{tmp.Close();return err}
	if err=tmp.Close();err!=nil{return err}
	if err=os.Rename(tmp.Name(),target);err!=nil{return err}
	d,err:=os.Open(dir)
	if err!=nil{return err}
	defer d.Close()
	return d.Sync()
}

func readFleetJSON(dir,name string,v any)error{
	if err:=checkCADirectory(dir);err!=nil{return err}
	fd,err:=syscall.Open(filepath.Join(dir,name),syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK,0)
	if err!=nil{return err}
	f:=os.NewFile(uintptr(fd),name)
	defer f.Close()
	st,err:=f.Stat()
	if err!=nil{return err}
	if !st.Mode().IsRegular()||st.Mode().Perm()!=0600||!ownedByProcess(st)||st.Size()>maxPairingFile{return ErrInvalidCertificate}
	data,err:=io.ReadAll(io.LimitReader(f,maxPairingFile+1))
	if err!=nil{return err}
	if len(data)>maxPairingFile{return ErrInvalidCertificate}
	dec:=json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err=dec.Decode(v);err!=nil{return ErrInvalidCertificate}
	var extra any
	if dec.Decode(&extra)!=io.EOF{return ErrInvalidCertificate}
	return nil
}

func loadIdentity(dir string)(localIdentity,error){
	var id localIdentity
	if err:=readFleetJSON(dir,"agent-identity.json",&id);err!=nil{return localIdentity{},err}
	csr,err:=parseAndValidateCSR([]byte(id.CSR))
	if err!=nil{return localIdentity{},err}
	block,err:=decodeSinglePEM([]byte(id.Key),fleetCertificateKeyType)
	if err!=nil{return localIdentity{},err}
	key,err:=x509.ParseECPrivateKey(block.Bytes)
	if err!=nil{return localIdentity{},err}
	pub,ok:=csr.PublicKey.(*ecdsa.PublicKey)
	if !ok||!samePublicKey(pub,&key.PublicKey){return localIdentity{},ErrInvalidCSR}
	return id,nil
}

// InitAgentIdentity returns only the public CSR. The private key stays on disk.
func InitAgentIdentity(dir string)([]byte,error){
	key,csr,err:=GenerateAgentKeyAndCSR()
	if err!=nil{return nil,err}
	if err=writeFleetJSON(dir,"agent-identity.json",localIdentity{Key:string(key),CSR:string(csr)});err!=nil{return nil,err}
	return csr,nil
}
func AgentCSR(dir string)([]byte,error){
	id,err:=loadIdentity(dir)
	if err!=nil{return nil,err}
	return []byte(id.CSR),nil
}

// InstallAgentPairing requires an out-of-band CA fingerprint and a matching
// locally generated private key. Import never overwrites an existing pairing.
func InstallAgentPairing(dir string,p Pairing,expectedCA string,now time.Time)error{
	if _,err:=p.Validate(expectedCA,now);err!=nil{return err}
	id,err:=loadIdentity(dir)
	if err!=nil{return err}
	if _,err=tls.X509KeyPair([]byte(p.AgentCertificate),[]byte(id.Key));err!=nil{return ErrInvalidCertificate}
	return writeFleetJSON(dir,"agent-pairing.json",savedPairing{Pairing:p,CAFingerprint:expectedCA})
}
// RotateAgentPairing replaces the pairing only for the same enrolled identity,
// endpoint and local private key. An expired stored leaf can be replaced.
func RotateAgentPairing(dir string, p Pairing, expectedCA string, now time.Time) error {
	if _, err := p.Validate(expectedCA, now); err != nil {
		return err
	}
	if err := checkCADirectory(dir); err != nil {
		return err
	}
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	var saved savedPairing
	if err := readFleetJSON(dir, "agent-pairing.json", &saved); err != nil {
		return err
	}
	if p.ControlPlaneID != saved.Pairing.ControlPlaneID || p.NodeID != saved.Pairing.NodeID || p.Endpoint != saved.Pairing.Endpoint {
		return ErrInvalidCertificate
	}
	id, err := loadIdentity(dir)
	if err != nil {
		return err
	}
	if _, err := tls.X509KeyPair([]byte(p.AgentCertificate), []byte(id.Key)); err != nil {
		return ErrInvalidCertificate
	}
	prior, err := parseLeafCertificate([]byte(saved.Pairing.AgentCertificate))
	if err != nil {
		return err
	}
	next, err := parseLeafCertificate([]byte(p.AgentCertificate))
	if err != nil {
		return err
	}
	if bytes.Equal(prior.Raw, next.Raw) && saved.CAFingerprint == expectedCA {
		return nil
	}
	if !next.NotBefore.After(prior.NotBefore) {
		return ErrInvalidCertificate
	}
	return replaceFleetJSON(dir, "agent-pairing.json", savedPairing{Pairing: p, CAFingerprint: expectedCA})
}

func LoadAgentPairing(dir string,now time.Time)(Pairing,[]byte,error){
	var saved savedPairing
	if err:=readFleetJSON(dir,"agent-pairing.json",&saved);err!=nil{return Pairing{},nil,err}
	if _,err:=saved.Pairing.validateStored(saved.CAFingerprint,now);err!=nil{return Pairing{},nil,err}
	id,err:=loadIdentity(dir)
	if err!=nil{return Pairing{},nil,err}
	if _,err=tls.X509KeyPair([]byte(saved.Pairing.AgentCertificate),[]byte(id.Key));err!=nil{return Pairing{},nil,ErrInvalidCertificate}
	// Legacy public pairing JSON may omit caFingerprint; the protected outer pin remains authoritative.
	saved.Pairing.CAFingerprint=saved.CAFingerprint
	return saved.Pairing,[]byte(id.Key),nil
}

// LoadCoreClient never issues a replacement certificate on a corrupt or
// expired file. Explicit re-pairing/rotation is a future operation.
func LoadCoreClient(dir,cp,node string,roots []byte,now time.Time)([]byte,[]byte,error){
	if !isFleetUUID(cp)||!isFleetUUID(node){return nil,nil,ErrInvalidNodeID}
	var v coreIdentity
	if err:=readFleetJSON(dir,"client-"+node+".json",&v);err!=nil{return nil,nil,err}
	if err:=VerifyControlPlaneClientCertificate([]byte(v.Certificate),roots,cp,node,now);err!=nil{return nil,nil,err}
	if _,err:=tls.X509KeyPair([]byte(v.Certificate),[]byte(v.Key));err!=nil{return nil,nil,ErrInvalidCertificate}
	return []byte(v.Certificate),[]byte(v.Key),nil
}

// PrepareCoreClient returns the current node-scoped Core client certificate,
// renewing it before expiry. New certificates are short-lived; legacy 90-day
// credentials are migrated on first use. The Agent trusts the pinned CA and
// SPIFFE identity, so a leaf renewal does not require re-pairing.
func PrepareCoreClient(dir,cp,node string,ca *CertificateAuthority,now time.Time)([]byte,error){
	if ca==nil||!isFleetUUID(cp)||!isFleetUUID(node)||now.IsZero(){return nil,ErrInvalidCertificate}
	name:="client-"+node+".json"
	var existing coreIdentity
	exists:=true
	err:=readFleetJSON(dir,name,&existing)
	if err==nil{
		if _,e:=tls.X509KeyPair([]byte(existing.Certificate),[]byte(existing.Key));e!=nil{return nil,ErrInvalidCertificate}
		if e:=verifyControlPlaneClientCertificateLifetime([]byte(existing.Certificate),ca.CertificatePEM(),cp,node);e!=nil{return nil,e}
		leaf,e:=parseLeafCertificate([]byte(existing.Certificate))
		if e!=nil{return nil,e}
		legacyLifetime:=leaf.NotAfter.Sub(leaf.NotBefore)>coreClientCertificateValidity+5*time.Minute
		validNow:=VerifyControlPlaneClientCertificate([]byte(existing.Certificate),ca.CertificatePEM(),cp,node,now)==nil
		if !legacyLifetime&&validNow&&leaf.NotAfter.Sub(now)>coreClientCertificateRenewBefore{
			return []byte(existing.Certificate),nil
		}
	}else if os.IsNotExist(err){
		exists=false
	}else{
		return nil,err
	}
	cert,key,err:=ca.IssueControlPlaneClientCertificate(cp,node,now,coreClientCertificateValidity)
	if err!=nil{return nil,err}
	updated:=coreIdentity{Certificate:string(cert),Key:string(key)}
	if exists{
		err=replaceFleetJSON(dir,name,updated)
	}else{
		err=writeFleetJSON(dir,name,updated)
		if os.IsExist(err){
			// Another request created the identity concurrently. Re-read it
			// rather than overwriting a credential we did not inspect.
			return PrepareCoreClient(dir,cp,node,ca,now)
		}
	}
	if err!=nil{return nil,err}
	return cert,nil
}
