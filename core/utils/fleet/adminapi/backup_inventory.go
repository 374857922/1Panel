package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

// Deliberately project safe display fields. Native cronjob responses include
// scripts, URL credentials, arguments and backup encryption secrets.
type backupPolicy struct {
	ID uint64 `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Spec string `json:"spec"`
	Status string `json:"status"`
	RetainCopies int `json:"retainCopies"`
	RetryTimes int `json:"retryTimes"`
	Timeout int `json:"timeout"`
	SourceAccounts []string `json:"sourceAccounts"`
	LastRecordStatus string `json:"lastRecordStatus"`
	LastRecordTime string `json:"lastRecordTime"`
}
type backupPolicyPage struct{
	Items []backupPolicy `json:"items"`
	Total int64 `json:"total"`
}
type backupPolicyNode struct{
	NodeID string `json:"nodeId"`
	Name string `json:"name"`
	DisplayName string `json:"displayName"`
	State string `json:"state"`
	Code string `json:"code,omitempty"`
	NativeTotal int64 `json:"nativeTotal"`
	Policies []backupPolicy `json:"policies"`
}
type backupRun struct{
	ID uint64 `json:"id"`
	CronjobID uint64 `json:"cronjobID"`
	StartTime string `json:"startTime"`
	Status string `json:"status"`
	Interval int `json:"interval"`
}
type backupRunPage struct{
	Items []backupRun `json:"items"`
	Total int64 `json:"total"`
}

func isBackupPolicy(kind string)bool{
	switch kind{case "directory","app","website","database","snapshot":return true}
	return false
}
func backupOnly(items []backupPolicy)[]backupPolicy{
	out:=make([]backupPolicy,0,len(items))
	for _,item:=range items{if item.ID>0&&isBackupPolicy(item.Type){out=append(out,item)}}
	return out
}
func backupPageNumber(value string)(int,bool){
	page,err:=strconv.Atoi(value)
	return page,err==nil&&page>=1&&page<=1000
}

// Native pagination is intentionally preserved: a page can contain no backup
// policies even though later pages do. NativeTotal is all matching cronjobs.
func(a API)backupInventory(c *gin.Context){
	count,err:=strconv.Atoi(c.DefaultQuery("limit","8"))
	page,valid:=backupPageNumber(c.DefaultQuery("page","1"))
	name:=strings.TrimSpace(c.Query("q"))
	if err!=nil||count<1||count>8||!valid||len(name)>128{fail(c,400,"FLEET_INVALID_INPUT");return}
	ctx:=c.Request.Context();who:=actor(c)
	var nodes []registry.Node
	if id:=c.Query("nodeId");id!=""{
		if c.Query("after")!=""||c.Query("group")!=""{fail(c,400,"FLEET_INVALID_INPUT");return}
		n,e:=a.Store.Get(ctx,id);if e!=nil{result(c,nil,e);return}
		nodes=[]registry.Node{n}
	}else{
		nodes,err=a.Store.List(ctx,registry.Search{After:c.Query("after"),Group:c.Query("group"),State:registry.Approved,Limit:count})
		if err!=nil{result(c,nil,err);return}
	}
	rows:=make([]backupPolicyNode,len(nodes))
	var wg sync.WaitGroup
	sem:=make(chan struct{},4)
	for i,n:=range nodes{
		wg.Add(1)
		go func(i int,n registry.Node){
			defer wg.Done()
			row:=backupPolicyNode{NodeID:n.ID,Name:n.Name,DisplayName:n.DisplayName,State:"unavailable",Policies:make([]backupPolicy,0)}
			defer func(){rows[i]=row}()
			select{case sem<-struct{}{}:case <-ctx.Done():row.Code="REQUEST_CANCELLED";return};defer func(){<-sem}()
			node,_,e:=a.eligibleNode(ctx,n.ID,"panel-proxy");if e!=nil{row.Code="NODE_UNAVAILABLE";return}
			req,cancel:=context.WithTimeout(ctx,15*time.Second);defer cancel()
			client,endpoint,e:=a.clientForNode(req,node);if e!=nil{row.Code="FLEET_CLIENT_UNAVAILABLE";return};defer client.CloseIdleConnections()
			watch,stop:=client.watch(req);defer stop()
			body,_:=json.Marshal(map[string]any{"page":page,"pageSize":50,"info":name,"groupIDs":[]uint{},"orderBy":"createdAt","order":"descending"})
			var native backupPolicyPage
			if e=nativeJSON(watch,client.Client,endpoint,who,http.MethodPost,"/api/v2/cronjobs/search",body,&native);e!=nil{row.State="error";row.Code="BACKUP_INVENTORY_UNAVAILABLE";return}
			row.State="online";row.NativeTotal=native.Total;row.Policies=backupOnly(native.Items)
		}(i,n)
	}
	wg.Wait()
	next:="";if c.Query("nodeId")==""&&len(nodes)==count{next=nodes[len(nodes)-1].ID}
	ok(c,gin.H{"nodes":rows,"nextAfter":next,"page":page,"pageSize":50})
}

func(a API)backupRuns(c *gin.Context){
	id,err:=strconv.ParseUint(c.Param("policy"),10,64)
	page,valid:=backupPageNumber(c.DefaultQuery("page","1"))
	days,e:=strconv.Atoi(c.DefaultQuery("days","30"))
	expectedName,expectedType:=c.Query("name"),c.Query("type")
	if err!=nil||id==0||!valid||e!=nil||days<1||days>90||len(expectedName)==0||len(expectedName)>256||!isBackupPolicy(expectedType){fail(c,400,"FLEET_INVALID_INPUT");return}
	ctx,cancel:=context.WithTimeout(c.Request.Context(),20*time.Second);defer cancel()
	node,_,err:=a.eligibleNode(ctx,c.Param("id"),"panel-proxy");if err!=nil{result(c,nil,err);return}
	client,endpoint,err:=a.clientForNode(ctx,node);if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return};defer client.CloseIdleConnections()
	watch,stop:=client.watch(ctx);defer stop()
	body,_:=json.Marshal(map[string]uint64{"id":id})
	var current backupPolicy
	if err=nativeJSON(watch,client.Client,endpoint,actor(c),http.MethodPost,"/api/v2/cronjobs/load/info",body,&current);err!=nil{fail(c,502,"FLEET_BACKUP_POLICY_UNAVAILABLE");return}
	if current.ID!=id||current.Name!=expectedName||current.Type!=expectedType||!isBackupPolicy(current.Type){fail(c,409,"FLEET_BACKUP_POLICY_CHANGED");return}
	now:=time.Now().UTC()
	body,_=json.Marshal(map[string]any{"page":page,"pageSize":20,"cronjobID":id,"startTime":now.AddDate(0,0,-days),"endTime":now,"status":""})
	var runs backupRunPage
	if err=nativeJSON(watch,client.Client,endpoint,actor(c),http.MethodPost,"/api/v2/cronjobs/search/records",body,&runs);err!=nil{fail(c,502,"FLEET_BACKUP_HISTORY_UNAVAILABLE");return}
	out:=make([]backupRun,0,len(runs.Items))
	for _,run:=range runs.Items{if run.CronjobID==id{out=append(out,run)}}
	runs.Items=out
	ok(c,runs)
}
