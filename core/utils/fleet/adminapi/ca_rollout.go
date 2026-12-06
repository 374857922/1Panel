package adminapi

import (
 "context"
 "encoding/json"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/gin-gonic/gin"
)

func(a API) caRollouts(c *gin.Context){
 n,yes:=limit(c);if !yes{return}
 v,err:=a.Store.ListCARollouts(c.Request.Context(),n);result(c,v,err)
}
func(a API) caRolloutNodes(c *gin.Context){
 n,yes:=limit(c);if !yes{return}
 v,err:=a.Store.CARolloutNodes(c.Request.Context(),c.Param("id"),c.Query("after"),n);result(c,v,err)
}
func(a API) caRoots(c *gin.Context)(string,*fleet.CertificateAuthority,*fleet.CertificateAuthority,bool){
 if a.LoadCA==nil||a.LoadCandidateCA==nil||a.PrepareCandidateClient==nil||a.LoadCandidateClient==nil{fail(c,503,"FLEET_CA_CANDIDATE_UNAVAILABLE");return "",nil,nil,false}
 cp,old,err:=a.LoadCA()
 if err!=nil||old==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return "",nil,nil,false}
 nextCP,next,err:=a.LoadCandidateCA()
 if err!=nil||next==nil||nextCP!=cp{fail(c,503,"FLEET_CA_CANDIDATE_UNAVAILABLE");return "",nil,nil,false}
 return cp,old,next,true
}
func(a API) beginCARollout(c *gin.Context){
 var input struct{
  Confirm bool `json:"confirm"`
  OldFingerprint string `json:"oldFingerprint"`
  NewFingerprint string `json:"newFingerprint"`
  Transition fleet.CATransition `json:"transition"`
 }
 if !read(c,&input){return}
 if !input.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 cp,old,next,yes:=a.caRoots(c);if !yes{return}
 of,e:=fleet.CertificateFingerprint(old.CertificatePEM())
 nf,f:=fleet.CertificateFingerprint(next.CertificatePEM())
 if e!=nil||f!=nil||of!=input.OldFingerprint||nf!=input.NewFingerprint{fail(c,409,"FLEET_STATE_CONFLICT");return}
 v,err:=a.Store.BeginCARollout(c.Request.Context(),actor(c),cp,of,nf,input.Transition);result(c,v,err)
}
func(a API) cancelCARollout(c *gin.Context){
 var v struct{Confirm bool `json:"confirm"`}
 if !read(c,&v){return}
 if !v.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 result(c,nil,a.Store.CancelCARollout(c.Request.Context(),actor(c),c.Param("id")))
}

func(a API) caBundle(c *gin.Context)(fleet.CARolloutBundle,[]byte,[]byte,string,bool){
 var zero fleet.CARolloutBundle
 cp,old,next,yes:=a.caRoots(c);if !yes{return zero,nil,nil,"",false}
 ctx:=c.Request.Context()
 p,e:=a.Store.GetCARollout(ctx,c.Param("id"));if e!=nil{result(c,nil,e);return zero,nil,nil,"",false}
 of,e:=fleet.CertificateFingerprint(old.CertificatePEM())
 nf,f:=fleet.CertificateFingerprint(next.CertificatePEM())
 if e!=nil||f!=nil||cp!=p.ControlPlaneID||of!=p.OldFingerprint||nf!=p.NewFingerprint{fail(c,409,"FLEET_STATE_CONFLICT");return zero,nil,nil,"",false}
 var manifest fleet.CATransition
 if json.Unmarshal(p.Manifest,&manifest)!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return zero,nil,nil,"",false}
 node:=c.Param("node")
 row,e:=a.Store.StageCARolloutNode(ctx,actor(c),p.ID,node,next)
 if e!=nil{result(c,nil,e);return zero,nil,nil,"",false}
 if e=a.Store.AuthorizeCARolloutProbe(ctx,p.ID,node,row.CandidateFingerprint);e!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return zero,nil,nil,"",false}
 if _,e=a.PrepareCandidateClient(cp,node,next);e!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return zero,nil,nil,"",false}
 cert,key,e:=a.LoadCandidateClient(cp,node,next.CertificatePEM())
 if e!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return zero,nil,nil,"",false}
 b:=fleet.CARolloutBundle{Transition:manifest,Pairing:fleet.Pairing{ControlPlaneID:cp,NodeID:node,Endpoint:row.Endpoint,CA:string(next.CertificatePEM()),AgentCertificate:string(row.Candidate),CoreCertificate:string(cert),CAFingerprint:nf}}
 ep,e:=b.Pairing.Validate(nf,time.Now())
 if e!=nil{fail(c,409,"FLEET_CERTIFICATE_INVALID");return zero,nil,nil,"",false}
 if _,e=fleet.CARolloutProbeEndpoint(ep);e!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return zero,nil,nil,"",false}
 return b,cert,key,row.CandidateFingerprint,true
}
func(a API) stageCARollout(c *gin.Context){
 var v struct{Confirm bool `json:"confirm"`}
 if !read(c,&v){return}
 if !v.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 b,_,_,_,yes:=a.caBundle(c);if yes{ok(c,b)}
}
func(a API) probeCARollout(c *gin.Context){
 var v struct{Confirm bool `json:"confirm"`}
 if !read(c,&v){return}
 if !v.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 b,cert,key,fp,yes:=a.caBundle(c);if !yes{return}
 p:=b.Pairing
 ep,e:=fleet.ParseAgentEndpoint(p.Endpoint);if e!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return}
 target,e:=fleet.CARolloutProbeEndpoint(ep);if e!=nil{fail(c,409,"FLEET_STATE_CONFLICT");return}
 id:=c.Param("id")
 client,e:=fleet.NewCoreHTTPClient([]byte(p.CA),cert,key,p.ControlPlaneID,p.NodeID,target,func(ctx context.Context,node,actual string)error{
  if node!=p.NodeID||actual!=fp{return fleet.ErrPeerDenied}
  return a.Store.AuthorizeCARolloutProbe(ctx,id,node,actual)
 })
 if e!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
 defer client.CloseIdleConnections()
 if _,e=fleet.ProbeHealth(c.Request.Context(),client,target,p.NodeID);e!=nil{fail(c,502,"FLEET_CA_PROBE_FAILED");return}
 result(c,nil,a.Store.RecordCARolloutProbe(c.Request.Context(),actor(c),id,p.NodeID,fp))
}

func(a API) caRolloutReadiness(c *gin.Context){
 v,err:=a.Store.CARolloutReadiness(c.Request.Context(),c.Param("id"));result(c,v,err)
}
