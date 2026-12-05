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

type managedNodeClient struct {
	*http.Client
	check func(context.Context) error
}

// watch ties the entire operation, including streaming bodies and multi-node
// copies, to the registry identities checked when the clients were built.
func (c *managedNodeClient) watch(ctx context.Context, others ...*managedNodeClient) (context.Context, context.CancelFunc) {
	return fleet.WatchAuthorization(ctx, 5*time.Second, func(ctx context.Context) error {
		if err := c.check(ctx); err != nil {
			return err
		}
		for _, other := range others {
			if err := other.check(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a API) clientForNode(ctx context.Context, n registry.Node) (*managedNodeClient, fleet.AgentEndpoint, error) {
	var zero fleet.AgentEndpoint
	if n.State != registry.Approved || a.LoadCA == nil || a.LoadClient == nil {
		return nil, zero, registry.ErrStateConflict
	}
	target, err := a.Store.GetNativeProxyTarget(ctx, n.Name)
	if err != nil || target.ID != n.ID || target.Endpoint != n.Endpoint || target.ProbeGeneration != n.ProbeGeneration || target.Fingerprint == "" {
		return nil, zero, registry.ErrStateConflict
	}
	check := func(ctx context.Context) error {
		current, err := a.Store.GetNativeProxyTarget(ctx, n.Name)
		if err != nil || current != target {
			return fleet.ErrPeerDenied
		}
		return nil
	}
	cp, ca, err := a.LoadCA()
	if err != nil || ca == nil {
		return nil, zero, fleet.ErrPeerDenied
	}
	endpoint, err := fleet.ParseAgentEndpoint(n.Endpoint)
	if err != nil || endpoint.URL() != n.Endpoint {
		return nil, zero, fleet.ErrPeerDenied
	}
	cert, key, err := a.LoadClient(cp, n.ID, ca.CertificatePEM())
	if err != nil {
		return nil, zero, err
	}
	authorize := func(ctx context.Context, id, fingerprint string) error {
		if id != target.ID || fingerprint != target.Fingerprint {
			return fleet.ErrPeerDenied
		}
		return check(ctx)
	}
	client, err := fleet.NewCoreStreamingHTTPClient(ca.CertificatePEM(), cert, key, cp, n.ID, endpoint, authorize)
	if err != nil {
		return nil, zero, err
	}
	return &managedNodeClient{Client: client, check: check}, endpoint, nil
}
func(a API)dockerClient(c *gin.Context)(*managedNodeClient,fleet.AgentEndpoint,registry.Node,bool){
	n,err:=a.Store.Get(c.Request.Context(),c.Param("id"));if err!=nil{result(c,nil,err);return nil,fleet.AgentEndpoint{},n,false}
	client,endpoint,err:=a.clientForNode(c.Request.Context(),n);if err!=nil{if errors.Is(err,registry.ErrStateConflict){result(c,nil,err)}else{fail(c,503,"FLEET_CLIENT_UNAVAILABLE")};return nil,endpoint,n,false}
	return client,endpoint,n,true
}
func(a API)containers(c *gin.Context){
	client,endpoint,_,yes:=a.dockerClient(c)
	if !yes{return}
	defer client.CloseIdleConnections()
	ctx, stop := client.watch(c.Request.Context())
	defer stop()
	items,err:=fleet.RemoteDockerList(ctx,client.Client,endpoint)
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
	watch, stop := client.watch(c.Request.Context())
	defer stop()
	ctx,cancel:=context.WithTimeout(watch,35*time.Second)
	err=fleet.RemoteDockerAction(ctx,client.Client,endpoint,action)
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
