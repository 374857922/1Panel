package adminapi

import (
	"net/http"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

// loadNode verifies the stored public server certificate and checks the
// current registry state before any key preparation or outbound request.
func (a API) loadNode(c *gin.Context)(string,*fleet.CertificateAuthority,registry.Node,registry.AgentCredential,fleet.AgentEndpoint,bool){
	var n registry.Node
	var cred registry.AgentCredential
	var endpoint fleet.AgentEndpoint
	if a.LoadCA==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return "",nil,n,cred,endpoint,false}
	cp,ca,err:=a.LoadCA()
	if err!=nil||ca==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return "",nil,n,cred,endpoint,false}
	n,err=a.Store.Get(c.Request.Context(),c.Param("id"))
	if err!=nil{result(c,nil,err);return "",nil,n,cred,endpoint,false}
	if n.State!=registry.Approved{fail(c,409,"FLEET_STATE_CONFLICT");return "",nil,n,cred,endpoint,false}
	cred,err=a.Store.GetCertificate(c.Request.Context(),n.ID)
	if err!=nil{result(c,nil,err);return "",nil,n,cred,endpoint,false}
	endpoint,err=fleet.ParseAgentEndpoint(n.Endpoint)
	if err!=nil||endpoint.URL()!=n.Endpoint||fleet.VerifyAgentCertificate(cred.Certificate,ca.CertificatePEM(),cp,n.ID,endpoint.Address(),time.Now())!=nil{
		fail(c,409,"FLEET_CERTIFICATE_INVALID");return "",nil,n,cred,endpoint,false
	}
	fp,err:=fleet.CertificateFingerprint(cred.Certificate)
	if err!=nil||fp!=cred.Fingerprint||a.Store.AuthorizeAgentPeer(c.Request.Context(),n.ID,fp)!=nil{
		fail(c,409,"FLEET_STATE_CONFLICT");return "",nil,n,cred,endpoint,false
	}
	return cp,ca,n,cred,endpoint,true
}

func (a API) pairing(c *gin.Context){
	if a.PrepareClient==nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	cp,ca,node,cred,endpoint,yes:=a.loadNode(c)
	if !yes{return}
	client,err:=a.PrepareClient(cp,node.ID,ca)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	p:=fleet.Pairing{ControlPlaneID:cp,NodeID:node.ID,Endpoint:endpoint.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(cred.Certificate),CoreCertificate:string(client)}
	fp,err:=fleet.CertificateFingerprint(ca.CertificatePEM())
	if err!=nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	if _,err=p.Validate(fp,time.Now());err!=nil{fail(c,409,"FLEET_CERTIFICATE_INVALID");return}
	// Refuse export after concurrent disable or revocation. Exported data
	// contains no secret and does not authorize operations by itself.
	if a.Store.AuthorizeAgentPeer(c.Request.Context(),node.ID,cred.Fingerprint)!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return}
	ok(c,p)
}

func (a API) probe(c *gin.Context){
	if a.LoadClient==nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	cp,ca,node,_,endpoint,yes:=a.loadNode(c)
	if !yes{return}
	roots:=ca.CertificatePEM()
	cert,key,err:=a.LoadClient(cp,node.ID,roots)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	client,err:=fleet.NewCoreHTTPClient(roots,cert,key,cp,node.ID,endpoint,a.Store.AuthorizeAgentPeer)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	start:=time.Now()
	health,err:=fleet.ProbeHealth(c.Request.Context(),client,endpoint,node.ID)
	if err!=nil{fail(c,http.StatusBadGateway,"FLEET_PROBE_FAILED");return}
	ok(c,gin.H{"health":health,"latencyMs":time.Since(start).Milliseconds(),"checkedAt":time.Now().UTC()})
}
