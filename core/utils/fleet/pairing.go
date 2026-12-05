package fleet

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Pairing contains only public material and the administrator-approved identity.
// The CA fingerprint must be verified independently before importing it.
type Pairing struct {
	ControlPlaneID string `json:"controlPlaneId"`
	NodeID string `json:"nodeId"`
	Endpoint string `json:"endpoint"`
	CA string `json:"ca"`
	AgentCertificate string `json:"agentCertificate"`
	CoreCertificate string `json:"coreCertificate"`
	CAFingerprint string `json:"caFingerprint,omitempty"`
}

func CertificateFingerprint(data []byte)(string,error){
	cert,err:=parseLeafCertificate(data)
	if err!=nil{return "",err}
	sum:=sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:]),nil
}

func (p Pairing) Validate(expectedCA string,now time.Time)(AgentEndpoint,error){
	target,err:=ParseAgentEndpoint(p.Endpoint)
	if err!=nil||target.URL()!=p.Endpoint{return AgentEndpoint{},ErrInvalidAgentEndpoint}
	fp,err:=CertificateFingerprint([]byte(p.CA))
	if err!=nil||fp!=expectedCA||(p.CAFingerprint!=""&&p.CAFingerprint!=fp){return AgentEndpoint{},ErrInvalidCA}
	root,err:=parseLeafCertificate([]byte(p.CA))
	if err!=nil||!root.IsCA||root.Subject.CommonName!="1Panel Fleet CA "+p.ControlPlaneID||root.CheckSignatureFrom(root)!=nil||now.Before(root.NotBefore)||!now.Before(root.NotAfter){return AgentEndpoint{},ErrInvalidCA}
	if err:=VerifyAgentCertificate([]byte(p.AgentCertificate),[]byte(p.CA),p.ControlPlaneID,p.NodeID,target.Address(),now);err!=nil{return AgentEndpoint{},err}
	if err:=VerifyControlPlaneClientCertificate([]byte(p.CoreCertificate),[]byte(p.CA),p.ControlPlaneID,p.NodeID,now);err!=nil{return AgentEndpoint{},err}
	return target,nil
}
