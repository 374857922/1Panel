package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/google/uuid"
	"github.com/gin-gonic/gin"
)

// Only native address/route changes are accepted, not arbitrary paths or commands.
func(a API)guardedNetworkChange(c *gin.Context){
	var req struct{Kind string `json:"kind"`; Remove bool `json:"remove"`; Change json.RawMessage `json:"change"`}
	if !read(c,&req){return}
	var change map[string]json.RawMessage
	if (req.Kind!="address"&&req.Kind!="routes")||json.Unmarshal(req.Change,&change)!=nil||change==nil||stringField(change,"interface")==""||stringField(change,"interface")!=stringField(change,"confirmation"){
		fail(c,400,"FLEET_INVALID_INPUT");return
	}
	ctx:=c.Request.Context()
	n,_,err:=a.eligibleNode(ctx,c.Param("id"),"panel-proxy")
	if err!=nil{result(c,nil,err);return}
	client,endpoint,err:=a.clientForNode(ctx,n)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return};defer client.CloseIdleConnections()
	op,err:=a.Store.BeginNativeOperation(ctx,actor(c),n,"network","guarded-change","")
	if err!=nil{result(c,nil,err);return}
	state:="unknown"
	defer func(){finishOperation(a.Store,c,op.ID,state)}()
	watch,stop:=client.watch(ctx);defer stop()
	token:=uuid.NewString()
	body,_:=json.Marshal(map[string]any{"token":token,"remove":req.Remove,"change":req.Change})
	apply,cancel:=context.WithTimeout(watch,2*time.Minute)
	status,raw,err:=fleet.RemotePanelRequest(apply,client.Client,endpoint,actor(c),http.MethodPost,"/api/v2/hosts/network/guarded/"+req.Kind,body)
	cancel()
	outcome,_:=nativeResponseState(status,raw,err)
	if outcome!="confirmed"{
		// Even an application error might occur after the native mutation.
		// Never send a commit token unless apply was acknowledged.
		fail(c,502,"FLEET_NETWORK_CHANGE_UNCONFIRMED");return
	}
	// The managed transport disables HTTP keepalives. This confirmation
	// must use a NEW TCP/mTLS connection, not the old established stream.
	confirm,done:=context.WithTimeout(watch,20*time.Second);defer done()
	payload,_:=json.Marshal(map[string]string{"token":token})
	status,raw,err=fleet.RemotePanelRequest(confirm,client.Client,endpoint,actor(c),http.MethodPost,"/api/v2/hosts/network/guarded/confirm",payload)
	outcome,_=nativeResponseState(status,raw,err)
	if outcome!="confirmed"{fail(c,502,"FLEET_NETWORK_CONFIRM_UNCERTAIN");return}
	state="confirmed"
	ok(c,gin.H{"operationId":op.ID,"state":state})
}
