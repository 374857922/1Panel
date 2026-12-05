package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

type inventoryNode struct {
	NodeID string `json:"nodeId"`
	Name string `json:"name"`
	State string `json:"state"`
	Containers int `json:"containers"`
	Code string `json:"code,omitempty"`
}
type inventoryContainer struct {
	NodeID string `json:"nodeId"`
	NodeName string `json:"nodeName"`
	Container fleet.ContainerSummary `json:"container"`
}
type inventoryResponse struct {
	Nodes []inventoryNode `json:"nodes"`
	Containers []inventoryContainer `json:"containers"`
	NextAfter string `json:"nextAfter,omitempty"`
}
func hasCapability(h registry.HealthStatus,name string)bool{
	if h.Health==nil{return false};for _,v:=range h.Health.Capabilities{if v==name{return true}};return false
}
func(a API)eligibleNode(ctx context.Context,id,capability string)(registry.Node,registry.HealthStatus,error){
	n,err:=a.Store.Get(ctx,id);if err!=nil{return n,registry.HealthStatus{},err}
	if n.State!=registry.Approved{return n,registry.HealthStatus{},registry.ErrStateConflict}
	h,err:=a.Store.Health(ctx,id);if err!=nil{return n,h,err}
	if h.Connectivity!="online"||!hasCapability(h,capability){return n,h,registry.ErrStateConflict}
	return n,h,nil
}
func(a API)containerInventory(c *gin.Context){
	limitValue,yes:=limit(c);if !yes{return}
	nodes,err:=a.Store.List(c.Request.Context(),registry.Search{After:c.Query("after"),State:registry.Approved,Limit:limitValue})
	if err!=nil{result(c,nil,err);return}
	out:=inventoryResponse{Nodes:make([]inventoryNode,len(nodes)),Containers:make([]inventoryContainer,0)}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem:=make(chan struct{},4)
	for i,node:=range nodes{
		wg.Add(1);go func(i int,n registry.Node){defer wg.Done();entry:=inventoryNode{NodeID:n.ID,Name:n.DisplayName};if entry.Name==""{entry.Name=n.Name}
			h,err:=a.Store.Health(c.Request.Context(),n.ID)
			if err!=nil||h.Connectivity!="online"{entry.State="unavailable";entry.Code="NODE_OFFLINE";mu.Lock();out.Nodes[i]=entry;mu.Unlock();return}
			if !hasCapability(h,"docker"){entry.State="unsupported";entry.Code="DOCKER_NOT_ENABLED";mu.Lock();out.Nodes[i]=entry;mu.Unlock();return}
			select{case sem<-struct{}{}:case <-c.Request.Context().Done():entry.State="unknown";entry.Code="REQUEST_CANCELLED";mu.Lock();out.Nodes[i]=entry;mu.Unlock();return}
			defer func(){<-sem}()
			ctx,cancel:=context.WithTimeout(c.Request.Context(),12*time.Second);defer cancel()
			client,endpoint,e:=a.clientForNode(ctx,n);if e!=nil{entry.State="unavailable";entry.Code="FLEET_CLIENT_UNAVAILABLE";mu.Lock();out.Nodes[i]=entry;mu.Unlock();return};defer client.CloseIdleConnections()
			watch,stop:=client.watch(ctx);defer stop()
			items,e:=fleet.RemoteDockerList(watch,client.Client,endpoint);if e!=nil{entry.State="error";entry.Code="DOCKER_UNAVAILABLE"}else{entry.State="online";entry.Containers=len(items);mu.Lock();for _,item:=range items{out.Containers=append(out.Containers,inventoryContainer{NodeID:n.ID,NodeName:entry.Name,Container:item})};mu.Unlock()}
			mu.Lock();out.Nodes[i]=entry;mu.Unlock()
		}(i,node)
	}
	wg.Wait()
	if len(nodes)==limitValue{out.NextAfter=nodes[len(nodes)-1].ID}
	ok(c,out)
}

type batchDockerTarget struct {NodeID string `json:"nodeId"`;ContainerID string `json:"containerId"`}
type batchDockerRequest struct {Action string `json:"action"`;Targets []batchDockerTarget `json:"targets"`;DryRun bool `json:"dryRun"`}
type batchActionResult struct {NodeID string `json:"nodeId"`;OperationID string `json:"operationId,omitempty"`;State string `json:"state"`;Code string `json:"code,omitempty"`}
func(a API)batchDockerAction(c *gin.Context){
	var req batchDockerRequest;if !read(c,&req){return}
	if len(req.Targets)==0||len(req.Targets)>registry.MaxBatchNodes{fail(c,400,"FLEET_INVALID_INPUT");return}
	seen:=map[string]bool{};for _,t:=range req.Targets{if seen[t.NodeID]||!(fleet.ContainerAction{ID:t.ContainerID,Action:req.Action}).Valid(){fail(c,400,"FLEET_INVALID_INPUT");return};seen[t.NodeID]=true}
	out:=make([]batchActionResult,len(req.Targets));var wg sync.WaitGroup;sem:=make(chan struct{},4)
	for i,target:=range req.Targets{wg.Add(1);go func(i int,t batchDockerTarget){defer wg.Done();res:=batchActionResult{NodeID:t.NodeID,State:"rejected"}
		n,_,err:=a.eligibleNode(c.Request.Context(),t.NodeID,"docker");if err!=nil{res.Code="NODE_UNAVAILABLE";out[i]=res;return}
		if req.DryRun{res.State="ready";out[i]=res;return}
		select{case sem<-struct{}{}:case <-c.Request.Context().Done():res.State="not_attempted";res.Code="REQUEST_CANCELLED";out[i]=res;return};defer func(){<-sem}()
		client,endpoint,err:=a.clientForNode(c.Request.Context(),n);if err!=nil{res.Code="FLEET_CLIENT_UNAVAILABLE";out[i]=res;return};defer client.CloseIdleConnections()
		action:=fleet.ContainerAction{ID:t.ContainerID,Action:req.Action};op,err:=a.Store.BeginOperation(c.Request.Context(),actor(c),n,action);if err!=nil{res.Code="OPERATION_NOT_RECORDED";out[i]=res;return};res.OperationID=op.ID
		watch,stop:=client.watch(c.Request.Context());defer stop()
		ctx,cancel:=context.WithTimeout(watch,35*time.Second);err=fleet.RemoteDockerAction(ctx,client.Client,endpoint,action);cancel()
		state:="confirmed";if err!=nil{state="unknown";res.Code="OPERATION_UNCONFIRMED"};finish,cancelFinish:=context.WithTimeout(context.WithoutCancel(c.Request.Context()),3*time.Second);_ = a.Store.FinishOperation(finish,op.ID,state);cancelFinish();res.State=state;out[i]=res
	}(i,target)}
	wg.Wait();ok(c,out)
}

type nativeBatchTarget struct {NodeID string `json:"nodeId"`;Body json.RawMessage `json:"body"`}
type nativeBatchRequest struct {Action string `json:"action"`;Targets []nativeBatchTarget `json:"targets"`;DryRun bool `json:"dryRun"`;Confirm bool `json:"confirm"`}
type nativeSpec struct {resource,action,method,path string;timeout time.Duration}
func nativeActionSpec(action string)(nativeSpec,bool){
	switch action{
	case "compose.create":return nativeSpec{"compose","create",http.MethodPost,"/api/v2/containers/compose",10*time.Minute},true
	case "compose.deploy":return nativeSpec{"compose","deploy",http.MethodPost,"/__compose_deploy",20*time.Minute},true
	case "compose.operate":return nativeSpec{"compose","operate",http.MethodPost,"/api/v2/containers/compose/operate",10*time.Minute},true
	case "compose.update":return nativeSpec{"compose","update",http.MethodPost,"/api/v2/containers/compose/update",20*time.Minute},true
	case "app.install":return nativeSpec{"app","install",http.MethodPost,"/api/v2/apps/install",20*time.Minute},true
	case "app.operate":return nativeSpec{"app","operate",http.MethodPost,"/api/v2/apps/installed/op",20*time.Minute},true
	case "backup.create":return nativeSpec{"backup","create",http.MethodPost,"/api/v2/backups/backup",30*time.Minute},true
	case "backup.restore":return nativeSpec{"backup","restore",http.MethodPost,"/api/v2/backups/recover",30*time.Minute},true
	default:return nativeSpec{},false
	}
}
func(a API)batchNative(c *gin.Context){
	var req nativeBatchRequest;if !read(c,&req){return}
	spec,valid:=nativeActionSpec(req.Action)
	if !valid||len(req.Targets)==0||len(req.Targets)>registry.MaxBatchNodes||req.Action=="backup.restore"&&!req.Confirm&&!req.DryRun{fail(c,400,"FLEET_INVALID_INPUT");return}
	seen:=map[string]bool{}
	for _,t:=range req.Targets{
		if seen[t.NodeID]||len(t.Body)==0||len(t.Body)>96<<10||!json.Valid(t.Body)||t.Body[0]!='{'{fail(c,400,"FLEET_INVALID_INPUT");return}
		if req.Action=="compose.deploy"{
			var payload struct{Create json.RawMessage `json:"create"`;Operate json.RawMessage `json:"operate"`}
			if json.Unmarshal(t.Body,&payload)!=nil||len(payload.Create)==0||len(payload.Operate)==0||len(payload.Create)>48<<10||len(payload.Operate)>48<<10||!json.Valid(payload.Create)||!json.Valid(payload.Operate)||payload.Create[0]!='{'||payload.Operate[0]!='{'{fail(c,400,"FLEET_INVALID_INPUT");return}
		}
		seen[t.NodeID]=true
	}
	out:=make([]batchActionResult,len(req.Targets));var wg sync.WaitGroup;sem:=make(chan struct{},4)
	for i,target:=range req.Targets{wg.Add(1);go func(i int,t nativeBatchTarget){defer wg.Done();res:=batchActionResult{NodeID:t.NodeID,State:"rejected"}
		n,_,err:=a.eligibleNode(c.Request.Context(),t.NodeID,"panel-proxy");if err!=nil{res.Code="NODE_OR_PANEL_PROXY_UNAVAILABLE";out[i]=res;return}
		if req.DryRun{res.State="ready";out[i]=res;return}
		select{case sem<-struct{}{}:case <-c.Request.Context().Done():res.State="not_attempted";res.Code="REQUEST_CANCELLED";out[i]=res;return};defer func(){<-sem}()
		client,endpoint,err:=a.clientForNode(c.Request.Context(),n);if err!=nil{res.Code="FLEET_CLIENT_UNAVAILABLE";out[i]=res;return};defer client.CloseIdleConnections()
		op,err:=a.Store.BeginNativeOperation(c.Request.Context(),actor(c),n,spec.resource,spec.action,"");if err!=nil{res.Code="OPERATION_NOT_RECORDED";out[i]=res;return};res.OperationID=op.ID
		watch,stop:=client.watch(c.Request.Context());defer stop()
		ctx,cancel:=context.WithTimeout(watch,spec.timeout)
		state:="unknown"
		if req.Action=="compose.deploy"{
			var payload struct{Create json.RawMessage `json:"create"`;Operate json.RawMessage `json:"operate"`};_ = json.Unmarshal(t.Body,&payload)
			status,body,callErr:=fleet.RemotePanelRequest(ctx,client.Client,endpoint,actor(c),http.MethodPost,"/api/v2/containers/compose",payload.Create)
			firstState,firstCode:=nativeResponseState(status,body,callErr)
			if firstState=="confirmed"{
				status,body,callErr=fleet.RemotePanelRequest(ctx,client.Client,endpoint,actor(c),http.MethodPost,"/api/v2/containers/compose/operate",payload.Operate)
				state,res.Code=nativeResponseState(status,body,callErr)
				if state!="confirmed"&&res.Code==""{res.Code="COMPOSE_CREATED_BUT_START_UNCONFIRMED"}
			}else{state=firstState;res.Code=firstCode}
		}else{
			status,body,callErr:=fleet.RemotePanelRequest(ctx,client.Client,endpoint,actor(c),spec.method,spec.path,t.Body)
			state,res.Code=nativeResponseState(status,body,callErr)
		}
		cancel()
		finish,cancelFinish:=context.WithTimeout(context.WithoutCancel(c.Request.Context()),3*time.Second);_ = a.Store.FinishOperation(finish,op.ID,state);cancelFinish();res.State=state;out[i]=res
	}(i,target)}
	wg.Wait();ok(c,out)
}

func nativeResponseState(status int,body []byte,callErr error)(string,string){
	if callErr!=nil{return "unknown","OPERATION_UNCONFIRMED"}
	if status>=400&&status<500{return "rejected","AGENT_HTTP_REJECTED"}
	if status<200||status>=300{return "unknown","OPERATION_UNCONFIRMED"}
	var envelope struct{Code int `json:"code"`}
	if json.Unmarshal(body,&envelope)==nil&&envelope.Code==200{return "confirmed",""}
	return "rejected","AGENT_API_REJECTED"
}
