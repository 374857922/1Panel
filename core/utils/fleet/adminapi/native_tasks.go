package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func stringField(m map[string]json.RawMessage,key string)string{
	var v string
	_ = json.Unmarshal(m[key],&v)
	return v
}
func positiveID(m map[string]json.RawMessage,key string)bool{
	var v uint64
	return json.Unmarshal(m[key],&v)==nil&&v>0
}
func prepareNativeBody(action string,raw json.RawMessage,confirm bool)(json.RawMessage,error){
	bad:=errors.New("invalid native payload")
	if len(raw)==0||len(raw)>80<<10{return nil,bad}
	if action=="backup.schedule"{return prepareBackupSchedule(raw,confirm)}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw,&m)!=nil||m==nil{return nil,bad}
	// Compatibility with the old two-phase payload: only submit create.
	// Native CreateCompose already runs UpWithTask.
	if action=="compose.deploy"&&m["create"]!=nil{
		var create map[string]json.RawMessage
		if json.Unmarshal(m["create"],&create)!=nil||create==nil{return nil,bad}
		m=create
	}
	name:=strings.TrimSpace(stringField(m,"name"))
	switch action{
	case "compose.create","compose.deploy":
		switch stringField(m,"from"){
		case "edit":if name==""&&stringField(m,"dirName")==""||strings.TrimSpace(stringField(m,"file"))==""{return nil,bad}
		case "path":if stringField(m,"path")==""{return nil,bad}
		case "template":if !positiveID(m,"template"){return nil,bad}
		default:return nil,bad
		}
	case "compose.operate":
		if name==""||stringField(m,"path")==""{return nil,bad}
		switch stringField(m,"operation"){
		case "up","start","restart","stop","down","rebuild":
		case "delete":if !confirm{return nil,bad}
		default:return nil,bad
		}
	case "compose.update":
		if name==""||stringField(m,"path")==""||stringField(m,"detailPath")==""||stringField(m,"content")==""{return nil,bad}
	case "app.install":
		if name==""||(!positiveID(m,"appDetailId")&&!(validAppSegment(stringField(m,"appKey"))&&validAppSegment(stringField(m,"version")))){return nil,bad}
		if stringField(m,"appKey")!=""&&!validAppSegment(stringField(m,"version")){return nil,bad}
	case "app.operate":
		if !positiveID(m,"installId"){return nil,bad}
		switch stringField(m,"operate"){
		case "start","stop","restart","rebuild","sync":
		case "upgrade":if (!positiveID(m,"detailId")&&!validAppSegment(stringField(m,"targetVersion")))||!confirm{return nil,bad}
		case "delete":if !confirm{return nil,bad}
		default:return nil,bad
		}
	case "backup.create","backup.restore":
		switch stringField(m,"type"){
		case "app","mysql","mariadb","mongodb","postgresql","website","redis","container","compose","mysql-cluster","postgresql-cluster","redis-cluster":
		default:return nil,bad
		}
		if name==""{return nil,bad}
		if action=="backup.restore"&&(stringField(m,"file")==""||!positiveID(m,"downloadAccountID")||!confirm){return nil,bad}
	default:return nil,bad
	}
	delete(m,"taskID")
	return json.Marshal(m)
}
func nativeTaskExpected(action string,m map[string]json.RawMessage)bool{
	switch action{
	case "compose.create","compose.deploy","compose.update","app.install","backup.create","backup.restore":return true
	case "app.operate":
		if stringField(m,"operate")=="sync"{return false}
		// Some native lifecycle paths are synchronous, some create a task
		// depending on the installed app. Treat all as submitted until verified.
		return true
	case "compose.operate":
		return stringField(m,"operation")=="rebuild"&&string(m["forcePull"])=="true"
	}
	return false
}
func nativeTaskState(ctx context.Context,client *http.Client,endpoint fleet.AgentEndpoint,actor,taskID string)(string,error){
	req,_:=json.Marshal(map[string]any{"page":1,"pageSize":1,"taskID":taskID,"type":"","status":""})
	status,body,err:=fleet.RemotePanelRequest(ctx,client,endpoint,actor,http.MethodPost,"/api/v2/logs/tasks/search",req)
	if err!=nil||status!=200{return "",errors.New("native task query unavailable")}
	var envelope struct{Code int `json:"code"`;Data struct{Items []struct{ID string `json:"id"`;Status string `json:"status"`} `json:"items"`} `json:"data"`}
	if json.Unmarshal(body,&envelope)!=nil||envelope.Code!=200{return "",errors.New("native task query rejected")}
	for _,item:=range envelope.Data.Items{if item.ID==taskID{return item.Status,nil}}
	return "",nil
}
func(a API)reconcileNativeTask(c *gin.Context){
	ctx:=c.Request.Context()
	op,err:=a.Store.Operation(ctx,c.Param("id"),c.Param("operation"))
	if err!=nil{result(c,nil,err);return}
	res:=batchActionResult{NodeID:op.NodeID,OperationID:op.ID,State:op.State}
	if op.ResourceType!="compose"&&op.ResourceType!="app"&&op.ResourceType!="backup"{fail(c,400,"FLEET_INVALID_INPUT");return}
	if _,err:=uuid.Parse(op.ResourceID);err!=nil{fail(c,400,"FLEET_NO_NATIVE_TASK");return}
	res.TaskID=op.ResourceID
	if op.State!="submitted"&&op.State!="started"&&op.State!="unknown"{ok(c,res);return}
	n,_,err:=a.eligibleNode(ctx,op.NodeID,"panel-proxy");if err!=nil{result(c,nil,err);return}
	client,endpoint,err:=a.clientForNode(ctx,n);if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return};defer client.CloseIdleConnections()
	watch,stop:=client.watch(ctx);defer stop()
	state,err:=nativeTaskState(watch,client.Client,endpoint,actor(c),op.ResourceID)
	if err!=nil{fail(c,502,"FLEET_TASK_QUERY_FAILED");return}
	switch state{
	case "Success":res.State="confirmed"
	case "Failed":res.State="rejected";res.Code="NATIVE_TASK_FAILED"
	default:res.Code="NATIVE_TASK_PENDING_OR_MISSING";ok(c,res);return
	}
	if err:=a.Store.ReconcileNativeOperation(ctx,op.ID,res.State);err!=nil{
		if errors.Is(err,registry.ErrStateConflict){
			latest,e:=a.Store.Operation(ctx,op.NodeID,op.ID)
			if e==nil&&(latest.State=="confirmed"||latest.State=="rejected"){res.State=latest.State;res.Code="";ok(c,res);return}
		}
		result(c,nil,err);return
	}
	ok(c,res)
}
