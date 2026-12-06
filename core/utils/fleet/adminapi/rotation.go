package adminapi

import (
	"encoding/hex"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

type rotationRequest struct {
	PreviousFingerprint string `json:"previousFingerprint"`
	Confirm bool `json:"confirm"`
}
func validRotationFingerprint(fp string)bool{
	b,err:=hex.DecodeString(fp)
	return err==nil&&len(b)==32
}

// Prepare a replacement leaf, but retain the old active pin until the
// target has actually activated the candidate.
func (a API) rotateCert(c *gin.Context){
	var input rotationRequest
	if !read(c,&input){return}
	if !input.Confirm||!validRotationFingerprint(input.PreviousFingerprint){fail(c,400,"FLEET_INVALID_INPUT");return}
	if a.LoadCA==nil||a.PrepareClient==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	cp,ca,err:=a.LoadCA()
	if err!=nil||ca==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	ctx:=c.Request.Context()
	id:=c.Param("id")
	n,err:=a.Store.Get(ctx,id)
	if err!=nil{result(c,nil,err);return}
	if n.State!=registry.Approved{fail(c,409,"FLEET_STATE_CONFLICT");return}
	current,err:=a.Store.GetCertificate(ctx,id)
	if err!=nil{result(c,nil,err);return}
	if current.Fingerprint!=input.PreviousFingerprint{fail(c,409,"FLEET_STATE_CONFLICT");return}
	client,err:=a.PrepareClient(cp,id,ca)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	v,err:=a.Store.StageAgentRotation(ctx,actor(c),id,cp,ca,90*24*time.Hour,input.PreviousFingerprint)
	if err!=nil{result(c,nil,err);return}
	fp,err:=fleet.CertificateFingerprint(ca.CertificatePEM())
	if err!=nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	p:=fleet.Pairing{ControlPlaneID:cp,NodeID:id,Endpoint:n.Endpoint,CA:string(ca.CertificatePEM()),AgentCertificate:string(v.Certificate),CoreCertificate:string(client),CAFingerprint:fp}
	if _,err=p.Validate(fp,time.Now());err!=nil{fail(c,409,"FLEET_CERTIFICATE_INVALID");return}
	if err=a.Store.AuthorizeStagedAgentProbe(ctx,id,v.Fingerprint);err!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return}
	ok(c,p)
}

func (a API) commitCertRotation(c *gin.Context){
	var input struct{
		PreviousFingerprint string `json:"previousFingerprint"`
		Confirm bool `json:"confirm"`
	}
	if !read(c,&input){return}
	if !input.Confirm||!validRotationFingerprint(input.PreviousFingerprint){fail(c,400,"FLEET_INVALID_INPUT");return}
	if a.LoadCA==nil||a.LoadClient==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	cp,ca,err:=a.LoadCA()
	if err!=nil||ca==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	ctx:=c.Request.Context()
	id:=c.Param("id")
	n,err:=a.Store.Get(ctx,id)
	if err!=nil{result(c,nil,err);return}
	v,err:=a.Store.GetStagedAgentRotation(ctx,id)
	if err!=nil{result(c,nil,err);return}
	if v.PreviousFingerprint!=input.PreviousFingerprint||a.Store.AuthorizeStagedAgentProbe(ctx,id,v.Fingerprint)!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return}
	endpoint,err:=fleet.ParseAgentEndpoint(n.Endpoint)
	if err!=nil||endpoint.URL()!=n.Endpoint||fleet.VerifyAgentCertificate(v.Certificate,ca.CertificatePEM(),cp,id,endpoint.Address(),time.Now())!=nil{fail(c,409,"FLEET_CERTIFICATE_INVALID");return}
	cert,key,err:=a.LoadClient(cp,id,ca.CertificatePEM())
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	// NewCoreHTTPClient does not reuse connections. The candidate-only
	// callback proves the exact staged certificate, not the old active pin.
	client,err:=fleet.NewCoreHTTPClient(ca.CertificatePEM(),cert,key,cp,id,endpoint,a.Store.AuthorizeStagedAgentProbe)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	defer client.CloseIdleConnections()
	if _,err=fleet.ProbeHealth(ctx,client,endpoint,id);err!=nil{fail(c,502,"FLEET_ROTATION_PROOF_FAILED");return}
	if err=a.Store.CommitAgentRotation(ctx,actor(c),id,v.PreviousFingerprint,v.Fingerprint);err!=nil{result(c,nil,err);return}
	ok(c,gin.H{"fingerprint":v.Fingerprint,"state":"confirmed"})
}
