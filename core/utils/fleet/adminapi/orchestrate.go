package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"github.com/google/uuid"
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
type batchActionResult struct {NodeID string `json:"nodeId"`;OperationID string `json:"operationId,omitempty"`;ContainerID string `json:"containerId,omitempty"`;TaskID string `json:"taskId,omitempty"`;State string `json:"state"`;Code string `json:"code,omitempty"`}
func(a API)batchDockerAction(c *gin.Context){
	var req batchDockerRequest;if !read(c,&req){return}
	if len(req.Targets)==0||len(req.Targets)>registry.MaxBatchNodes{fail(c,400,"FLEET_INVALID_INPUT");return}
	seen:=map[string]bool{}
	groups:=map[string][]int{}
	for i,t:=range req.Targets{
		id,e:=uuid.Parse(t.NodeID)
		key:=t.NodeID+":"+t.ContainerID
		if e!=nil||id==uuid.Nil||id.String()!=t.NodeID||seen[key]||!(fleet.ContainerAction{ID:t.ContainerID,Action:req.Action}).Valid(){fail(c,400,"FLEET_INVALID_INPUT");return}
		seen[key]=true;groups[t.NodeID]=append(groups[t.NodeID],i)
	}
	out:=make([]batchActionResult,len(req.Targets));var wg sync.WaitGroup;sem:=make(chan struct{},4)
	ctx:=c.Request.Context();who:=actor(c)
	// One worker per node; multiple containers on that node execute
	// sequentially because the existing Agent has a single Docker mutation slot.
	for _,indices:=range groups{wg.Add(1);go func(indices []int){defer wg.Done()
		for _,i:=range indices{t:=req.Targets[i];out[i]=batchActionResult{NodeID:t.NodeID,ContainerID:t.ContainerID,State:"rejected"}}
		select{case sem<-struct{}{}:case <-ctx.Done():for _,i:=range indices{out[i].State="not_attempted";out[i].Code="REQUEST_CANCELLED"};return}
		defer func(){<-sem}()
		n,_,err:=a.eligibleNode(ctx,req.Targets[indices[0]].NodeID,"docker")
		if err!=nil{for _,i:=range indices{out[i].Code="NODE_UNAVAILABLE"};return}
		client,endpoint,err:=a.clientForNode(ctx,n)
		if err!=nil{for _,i:=range indices{out[i].Code="FLEET_CLIENT_UNAVAILABLE"};return};defer client.CloseIdleConnections()
		watch,stop:=client.watch(ctx);defer stop()
		query,cancel:=context.WithTimeout(watch,12*time.Second)
		containers,err:=fleet.RemoteDockerList(query,client.Client,endpoint);cancel()
		if err!=nil{for _,i:=range indices{out[i].Code="DOCKER_INVENTORY_UNAVAILABLE"};return}
		present:=map[string]bool{};for _,item:=range containers{present[item.ID]=true}
		for _,i:=range indices{
			t:=req.Targets[i];res:=&out[i]
			if watch.Err()!=nil{res.State="not_attempted";res.Code="REQUEST_CANCELLED";continue}
			if !present[t.ContainerID]{res.Code="CONTAINER_NOT_FOUND";continue}
			if req.DryRun{res.State="ready";continue}
			action:=fleet.ContainerAction{ID:t.ContainerID,Action:req.Action}
			op,err:=a.Store.BeginOperation(watch,who,n,action);if err!=nil{res.Code="OPERATION_NOT_RECORDED";continue};res.OperationID=op.ID
			call,done:=context.WithTimeout(watch,35*time.Second)
			err=fleet.RemoteDockerAction(call,client.Client,endpoint,action);done()
			state:="confirmed";if err!=nil{state="unknown";res.Code="OPERATION_UNCONFIRMED"}
			finish,cancelFinish:=context.WithTimeout(context.WithoutCancel(ctx),3*time.Second)
			if e:=a.Store.FinishOperation(finish,op.ID,state);e!=nil{state="unknown";res.Code="OPERATION_AUDIT_UNCONFIRMED"};cancelFinish()
			res.State=state
		}
	}(indices)}

	wg.Wait();ok(c,out)
}

type nativeBatchTarget struct {NodeID string `json:"nodeId"`;Body json.RawMessage `json:"body"`}
type nativeBatchRequest struct {Action string `json:"action"`;Targets []nativeBatchTarget `json:"targets"`;DryRun bool `json:"dryRun"`;Confirm bool `json:"confirm"`}
type nativeSpec struct {resource,action,method,path string;timeout time.Duration}
func nativeActionSpec(action string)(nativeSpec,bool){
	switch action{
	case "compose.create":return nativeSpec{"compose","create",http.MethodPost,"/api/v2/containers/compose",10*time.Minute},true
	case "compose.deploy":return nativeSpec{"compose","deploy",http.MethodPost,"/api/v2/containers/compose",20*time.Minute},true
	case "compose.operate":return nativeSpec{"compose","operate",http.MethodPost,"/api/v2/containers/compose/operate",10*time.Minute},true
	case "compose.update":return nativeSpec{"compose","update",http.MethodPost,"/api/v2/containers/compose/update",20*time.Minute},true
	case "app.install":return nativeSpec{"app","install",http.MethodPost,"/api/v2/apps/install",20*time.Minute},true
	case "app.operate":return nativeSpec{"app","operate",http.MethodPost,"/api/v2/apps/installed/op",20*time.Minute},true
	case "backup.schedule":return nativeSpec{"backup","schedule",http.MethodPost,"/api/v2/cronjobs",30*time.Second},true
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
	for i,t:=range req.Targets{
		id,err:=uuid.Parse(t.NodeID)
		if err!=nil||id==uuid.Nil||id.String()!=t.NodeID||seen[t.NodeID]{fail(c,400,"FLEET_INVALID_INPUT");return}
		body,err:=prepareNativeBody(req.Action,t.Body,req.Confirm||req.DryRun)
		if err!=nil{fail(c,400,"FLEET_INVALID_INPUT");return}
		req.Targets[i].Body=body
		seen[t.NodeID]=true
	}
	out:=make([]batchActionResult,len(req.Targets));var wg sync.WaitGroup;sem:=make(chan struct{},4)
	for i,target:=range req.Targets{wg.Add(1);go func(i int,t nativeBatchTarget){defer wg.Done();res:=batchActionResult{NodeID:t.NodeID,State:"rejected"}
		n,_,err:=a.eligibleNode(c.Request.Context(),t.NodeID,"panel-proxy");if err!=nil{res.Code="NODE_OR_PANEL_PROXY_UNAVAILABLE";out[i]=res;return}
		composeCreate:=req.Action=="compose.create"||req.Action=="compose.deploy"
		appAction:=req.Action=="app.install"||req.Action=="app.operate"
		if req.DryRun&&!composeCreate&&!appAction&&req.Action!="backup.schedule"{res.State="ready";out[i]=res;return}
		select{case sem<-struct{}{}:case <-c.Request.Context().Done():res.State="not_attempted";res.Code="REQUEST_CANCELLED";out[i]=res;return};defer func(){<-sem}()
		client,endpoint,err:=a.clientForNode(c.Request.Context(),n);if err!=nil{res.Code="FLEET_CLIENT_UNAVAILABLE";out[i]=res;return};defer client.CloseIdleConnections()
		if composeCreate{
			// Reuse native Compose config and duplicate-project validation.
			// The test route does not deploy or start containers.
			watch,stop:=client.watch(c.Request.Context())
			check,cancel:=context.WithTimeout(watch,25*time.Second)
			status,body,e:=fleet.RemotePanelRequest(check,client.Client,endpoint,actor(c),http.MethodPost,"/api/v2/containers/compose/test",t.Body)
			cancel();stop()
			var validation struct{Code int `json:"code"`;Data bool `json:"data"`}
			if e!=nil||status!=200||json.Unmarshal(body,&validation)!=nil||validation.Code!=200||!validation.Data{
				res.Code="COMPOSE_PREFLIGHT_FAILED";out[i]=res;return
			}
		}
		var payload map[string]json.RawMessage
		_ = json.Unmarshal(t.Body,&payload)
		if appAction{
			watch,stop:=client.watch(c.Request.Context());check,cancel:=context.WithTimeout(watch,25*time.Second)
			err:=resolveAppPayload(check,client.Client,endpoint,actor(c),req.Action,payload);cancel();stop()
			if err!=nil{res.Code="APP_PREFLIGHT_FAILED";out[i]=res;return}
		}
		if req.Action=="backup.schedule"{
			watch,stop:=client.watch(c.Request.Context());check,cancel:=context.WithTimeout(watch,15*time.Second)
			specBody,_:=json.Marshal(map[string]string{"spec":stringField(payload,"spec")})
			status,response,e:=fleet.RemotePanelRequest(check,client.Client,endpoint,actor(c),http.MethodPost,"/api/v2/cronjobs/next",specBody)
			cancel();stop()
			var v struct{Code int `json:"code"`;Data []string `json:"data"`}
			if e!=nil||status!=200||json.Unmarshal(response,&v)!=nil||v.Code!=200||len(v.Data)==0{res.Code="BACKUP_SCHEDULE_PREFLIGHT_FAILED";out[i]=res;return}
		}
		if req.DryRun{res.State="ready";out[i]=res;return}
		// Each dispatch has its own Core-generated native task ID. Never
		// replay a browser-supplied task ID on multiple nodes.
		taskID:=uuid.NewString()
		if req.Action!="backup.schedule"{payload["taskID"],_=json.Marshal(taskID)}
		body,_:=json.Marshal(payload)
		tracked:=nativeTaskExpected(req.Action,payload)
		resourceID:=""
		if tracked{resourceID=taskID;res.TaskID=taskID}
		op,err:=a.Store.BeginNativeOperation(c.Request.Context(),actor(c),n,spec.resource,spec.action,resourceID);if err!=nil{res.Code="OPERATION_NOT_RECORDED";out[i]=res;return};res.OperationID=op.ID
		watch,stop:=client.watch(c.Request.Context());defer stop()
		ctx,cancel:=context.WithTimeout(watch,spec.timeout)
		status,response,callErr:=fleet.RemotePanelRequest(ctx,client.Client,endpoint,actor(c),spec.method,spec.path,body)
		state,code:=nativeResponseState(status,response,callErr)
		if state=="confirmed"&&tracked{
			state,code="submitted","NATIVE_TASK_SUBMITTED"
			if taskState,e:=nativeTaskState(ctx,client.Client,endpoint,actor(c),taskID);e==nil{
				if taskState=="Success"{state,code="confirmed",""}else if taskState=="Failed"{state,code="rejected","NATIVE_TASK_FAILED"}
			}
		}
		cancel()
		finish,cancelFinish:=context.WithTimeout(context.WithoutCancel(c.Request.Context()),3*time.Second)
		if err:=a.Store.FinishOperation(finish,op.ID,state);err!=nil{
			// A concurrent task reconciliation may already have recorded proof.
			latest,e:=a.Store.Operation(finish,n.ID,op.ID)
			if e==nil&&(latest.State=="confirmed"||latest.State=="rejected"){state,code=latest.State,""}else{state,code="unknown","OPERATION_AUDIT_UNCONFIRMED"}
		}
		cancelFinish();res.State=state;res.Code=code;out[i]=res

	}(i,target)}
	wg.Wait();ok(c,out)
}

func nativeResponseState(status int,body []byte,callErr error)(string,string){
	if callErr!=nil{return "unknown","OPERATION_UNCONFIRMED"}
	if status>=400&&status<500{return "rejected","AGENT_HTTP_REJECTED"}
	if status<200||status>=300{return "unknown","OPERATION_UNCONFIRMED"}
	var envelope struct{Code int `json:"code"`}
	if json.Unmarshal(body,&envelope)!=nil||envelope.Code==0{return "unknown","AGENT_RESPONSE_UNCONFIRMED"}
	if envelope.Code==200{return "confirmed",""}
	return "rejected","AGENT_API_REJECTED"
}
