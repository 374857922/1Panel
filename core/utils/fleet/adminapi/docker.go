package adminapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

func(a API)clientForNode(ctx context.Context,n registry.Node)(*http.Client,fleet.AgentEndpoint,error){
	var zero fleet.AgentEndpoint
	if n.State!=registry.Approved||a.LoadCA==nil||a.LoadClient==nil{return nil,zero,registry.ErrStateConflict}
	cp,ca,err:=a.LoadCA();if err!=nil||ca==nil{return nil,zero,fleet.ErrPeerDenied}
	if _,err=a.Store.GetCertificate(ctx,n.ID);err!=nil{return nil,zero,err}
	endpoint,err:=fleet.ParseAgentEndpoint(n.Endpoint);if err!=nil||endpoint.URL()!=n.Endpoint{return nil,zero,fleet.ErrPeerDenied}
	cert,key,err:=a.LoadClient(cp,n.ID,ca.CertificatePEM());if err!=nil{return nil,zero,err}
	client,err:=fleet.NewCoreStreamingHTTPClient(ca.CertificatePEM(),cert,key,cp,n.ID,endpoint,a.Store.AuthorizeAgentPeer)
	if err!=nil{return nil,zero,err}
	return client,endpoint,nil
}
func(a API)dockerClient(c *gin.Context)(*http.Client,fleet.AgentEndpoint,registry.Node,bool){
	n,err:=a.Store.Get(c.Request.Context(),c.Param("id"));if err!=nil{result(c,nil,err);return nil,fleet.AgentEndpoint{},n,false}
	client,endpoint,err:=a.clientForNode(c.Request.Context(),n);if err!=nil{if errors.Is(err,registry.ErrStateConflict){result(c,nil,err)}else{fail(c,503,"FLEET_CLIENT_UNAVAILABLE")};return nil,endpoint,n,false}
	return client,endpoint,n,true
}
func(a API)containers(c *gin.Context){
	client,endpoint,_,yes:=a.dockerClient(c)
	if !yes{return}
	defer client.CloseIdleConnections()
	items,err:=fleet.RemoteDockerList(c.Request.Context(),client,endpoint)
	if err!=nil{fail(c,502,"FLEET_DOCKER_UNAVAILABLE");return}
	ok(c,items)
}
func(a API)containerAction(c *gin.Context){
	var action fleet.ContainerAction
	if !read(c,&action){return}
	if !action.Valid(){fail(c,400,"FLEET_INVALID_INPUT");return}
	client,endpoint,node,yes:=a.dockerClient(c)
	if !yes{return}
	defer client.CloseIdleConnections()
	op,err:=a.Store.BeginOperation(c.Request.Context(),actor(c),node,action)
	if err!=nil{result(c,nil,err);return}
	client.Timeout=40*time.Second
	ctx,cancel:=context.WithTimeout(c.Request.Context(),35*time.Second)
	err=fleet.RemoteDockerAction(ctx,client,endpoint,action)
	cancel()
	state:="confirmed"
	if err!=nil{state="unknown"}
	// Do not retry a side effect after timeout or a lost response.
	// Preserve the result even if the browser has disconnected.
	finish,cancelFinish:=context.WithTimeout(context.WithoutCancel(c.Request.Context()),2*time.Second)
	defer cancelFinish()
	if e:=a.Store.FinishOperation(finish,op.ID,state);e!=nil{
		c.JSON(502,gin.H{"code":502,"message":"FLEET_OPERATION_UNCONFIRMED","data":gin.H{"operationId":op.ID,"state":"unknown"}});return
	}
	if state=="unknown"{c.JSON(502,gin.H{"code":502,"message":"FLEET_OPERATION_UNCONFIRMED","data":gin.H{"operationId":op.ID,"state":state}});return}
	ok(c,gin.H{"operationId":op.ID,"state":state})
}
func(a API)operations(c *gin.Context){
	n,yes:=limit(c);if !yes{return}
	v,err:=a.Store.Operations(c.Request.Context(),c.Param("id"),n)
	result(c,v,err)
}
