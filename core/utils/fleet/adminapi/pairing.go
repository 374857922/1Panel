package adminapi

import (
	"net/http"
	"errors"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/monitor"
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
	fp,err:=fleet.CertificateFingerprint(ca.CertificatePEM())
	p:=fleet.Pairing{ControlPlaneID:cp,NodeID:node.ID,Endpoint:endpoint.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(cred.Certificate),CoreCertificate:string(client),CAFingerprint:fp}
	if err!=nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	if _,err=p.Validate(fp,time.Now());err!=nil{fail(c,409,"FLEET_CERTIFICATE_INVALID");return}
	// Refuse export after concurrent disable or revocation. Exported data
	// contains no secret and does not authorize operations by itself.
	if a.Store.AuthorizeAgentPeer(c.Request.Context(),node.ID,cred.Fingerprint)!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return}
	ok(c,p)
}

func (a API) probe(c *gin.Context){
	if a.LoadClient==nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	_,_,node,_,_,yes:=a.loadNode(c)
	if !yes{return}
	m:=monitor.Monitor{Store:a.Store,LoadCA:a.LoadCA,LoadClient:a.LoadClient,OnHealthEvent:a.OnHealthEvent}
	v,err:=m.Probe(c.Request.Context(),node)
	if errors.Is(err,monitor.ErrUnconfigured){fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	if errors.Is(err,registry.ErrStateConflict){result(c,nil,err);return}
	if err!=nil{fail(c,http.StatusBadGateway,"FLEET_PROBE_FAILED");return}
	ok(c,gin.H{"health":v.Health,"latencyMs":v.LatencyMs,"checkedAt":v.LastProbeAt})
}

func (a API) healthStatus(c *gin.Context){
	v,err:=a.Store.Health(c.Request.Context(),c.Param("id"))
	result(c,v,err)
}
