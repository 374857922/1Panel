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
func LoadAgentPairing(dir string,now time.Time)(Pairing,[]byte,error){
	var saved savedPairing
	if err:=readFleetJSON(dir,"agent-pairing.json",&saved);err!=nil{return Pairing{},nil,err}
	if _,err:=saved.Pairing.Validate(saved.CAFingerprint,now);err!=nil{return Pairing{},nil,err}
	id,err:=loadIdentity(dir)
	if err!=nil{return Pairing{},nil,err}
	if _,err=tls.X509KeyPair([]byte(saved.Pairing.AgentCertificate),[]byte(id.Key));err!=nil{return Pairing{},nil,ErrInvalidCertificate}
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

// PrepareCoreClient is idempotent for an existing valid credential. The
// caller must authorize the node before invoking it.
func PrepareCoreClient(dir,cp,node string,ca *CertificateAuthority,now time.Time)([]byte,error){
	if ca==nil||!isFleetUUID(cp)||!isFleetUUID(node){return nil,ErrInvalidCertificate}
	cert,_,err:=LoadCoreClient(dir,cp,node,ca.CertificatePEM(),now)
	if err==nil{return cert,nil}
	if !os.IsNotExist(err){return nil,err}
	cert,key,err:=ca.IssueControlPlaneClientCertificate(cp,node,now,90*24*time.Hour)
	if err!=nil{return nil,err}
	err=writeFleetJSON(dir,"client-"+node+".json",coreIdentity{Certificate:string(cert),Key:string(key)})
	if err!=nil&&!os.IsExist(err){return nil,err}
	cert,_,err=LoadCoreClient(dir,cp,node,ca.CertificatePEM(),now)
	return cert,err
}
