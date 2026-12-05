package adminapi

import (
	"context"
	"net/http"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

func(a API)dockerClient(c *gin.Context)(*http.Client,fleet.AgentEndpoint,registry.Node,bool){
	cp,ca,n,_,endpoint,yes:=a.loadNode(c)
	if !yes{return nil,endpoint,n,false}
	if a.LoadClient==nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return nil,endpoint,n,false}
	roots:=ca.CertificatePEM()
	cert,key,err:=a.LoadClient(cp,n.ID,roots)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return nil,endpoint,n,false}
	client,err:=fleet.NewCoreHTTPClient(roots,cert,key,cp,n.ID,endpoint,a.Store.AuthorizeAgentPeer)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return nil,endpoint,n,false}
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
