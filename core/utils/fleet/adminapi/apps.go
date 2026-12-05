package adminapi

import (
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "regexp"
 "strconv"
 "strings"
 "sync"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/gin-gonic/gin"
)

// Only display metadata crosses the inventory boundary. Native responses
// may contain environment variables, credentials, Compose and messages.
type appSummary struct {
 ID uint64 `json:"id"`
 Name string `json:"name"`
 AppKey string `json:"appKey"`
 AppName string `json:"appName"`
 Version string `json:"version"`
 Status string `json:"status"`
 HttpPort int `json:"httpPort"`
 Ready int `json:"ready"`
 Total int `json:"total"`
}
type appPage struct {
 Items []appSummary `json:"items"`
 Total int64 `json:"total"`
}
type appInventoryNode struct {
 NodeID string `json:"nodeId"`
 Name string `json:"name"`
 State string `json:"state"`
 Code string `json:"code,omitempty"`
 Total int64 `json:"total"`
 Apps []appSummary `json:"apps"`
}
func nativeJSON(ctx context.Context,client *http.Client,endpoint fleet.AgentEndpoint,actor,method,route string,body []byte,dst any)error{
 status,raw,err:=fleet.RemotePanelRequest(ctx,client,endpoint,actor,method,route,body)
 if err!=nil||status!=200{return errors.New("native query unavailable")}
 var envelope struct{Code int `json:"code"`;Data json.RawMessage `json:"data"`}
 if json.Unmarshal(raw,&envelope)!=nil||envelope.Code!=200||len(envelope.Data)==0||string(envelope.Data)=="null"||json.Unmarshal(envelope.Data,dst)!=nil{return errors.New("native query rejected")}
 return nil
}
func(a API)appInventory(c *gin.Context){
 count,err:=strconv.Atoi(c.DefaultQuery("limit","8"));if err!=nil||count<1||count>8{fail(c,400,"FLEET_APP_INVENTORY_LIMIT");return}
 page,err:=strconv.Atoi(c.DefaultQuery("page","1"));name:=strings.TrimSpace(c.Query("q"))
 if err!=nil||page<1||page>1000||len(name)>128{fail(c,400,"FLEET_INVALID_INPUT");return}
 ctx:=c.Request.Context();who:=actor(c)
 nodes,err:=a.Store.List(ctx,registry.Search{After:c.Query("after"),Group:c.Query("group"),State:registry.Approved,Limit:count})
 if err!=nil{result(c,nil,err);return}
 items:=make([]appInventoryNode,len(nodes))
 var wg sync.WaitGroup;sem:=make(chan struct{},4)
 for i,n:=range nodes{
 wg.Add(1);go func(i int,n registry.Node){defer wg.Done()
  row:=appInventoryNode{NodeID:n.ID,Name:n.DisplayName,State:"unavailable",Apps:make([]appSummary,0)}
  if row.Name==""{row.Name=n.Name};defer func(){items[i]=row}()
  select{case sem<-struct{}{}:case <-ctx.Done():row.Code="REQUEST_CANCELLED";return};defer func(){<-sem}()
  if _,_,e:=a.eligibleNode(ctx,n.ID,"panel-proxy");e!=nil{row.Code="NODE_UNAVAILABLE";return}
  request,cancel:=context.WithTimeout(ctx,15*time.Second);defer cancel()
  client,endpoint,e:=a.clientForNode(request,n);if e!=nil{row.Code="FLEET_CLIENT_UNAVAILABLE";return};defer client.CloseIdleConnections()
  watch,stop:=client.watch(request);defer stop()
  body,_:=json.Marshal(map[string]any{"page":page,"pageSize":20,"name":name,"sync":false,"checkUpdate":false})
  var result appPage
  if e=nativeJSON(watch,client.Client,endpoint,who,http.MethodPost,"/api/v2/apps/installed/search",body,&result);e!=nil{row.State="error";row.Code="APP_INVENTORY_UNAVAILABLE";return}
  row.State="online";row.Total=result.Total;if result.Items!=nil{row.Apps=result.Items}
 }(i,n)}
 wg.Wait()
 next:="";if len(nodes)==count{next=nodes[len(nodes)-1].ID}
 ok(c,gin.H{"nodes":items,"nextAfter":next,"page":page,"pageSize":20})
}
var appRouteSegment=regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
func validAppSegment(s string)bool{return appRouteSegment.MatchString(s)}
func resolveAppDetail(ctx context.Context,client *http.Client,endpoint fleet.AgentEndpoint,who,key,version string)(uint64,error){
 if !validAppSegment(key)||!validAppSegment(version){return 0,errors.New("invalid app key or version")}
 var data struct{ID uint64 `json:"id"`}
 err:=nativeJSON(ctx,client,endpoint,who,http.MethodGet,"/api/v2/apps/detail/node/"+key+"/"+version,nil,&data)
 if err!=nil||data.ID==0{return 0,errors.New("app version unavailable")}
 return data.ID,nil
}
// Prepare application requests with the target Agent's own catalog and
// installed ID. The native install/operate endpoint still validates params.
func resolveAppPayload(ctx context.Context,client *http.Client,endpoint fleet.AgentEndpoint,who,action string,payload map[string]json.RawMessage)error{
 if action=="app.install"{
  if key:=stringField(payload,"appKey");key!=""{
   id,err:=resolveAppDetail(ctx,client,endpoint,who,key,stringField(payload,"version"));if err!=nil{return err}
   payload["appDetailId"],_=json.Marshal(id)
  }
  // Never use the upstream node-push mechanism for Fleet dispatch.
  delete(payload,"nodes");delete(payload,"pushNode")
  return nil
 }
 var id uint64
 if json.Unmarshal(payload["installId"],&id)!=nil||id==0{return errors.New("invalid installation ID")}
 var app appSummary
 if err:=nativeJSON(ctx,client,endpoint,who,http.MethodGet,fmt.Sprintf("/api/v2/apps/installed/info/%d",id),nil,&app);err!=nil||app.ID!=id{return errors.New("installed app unavailable")}
 if name:=stringField(payload,"expectedName");name!=""&&name!=app.Name{return errors.New("installed app name changed")}
 if key:=stringField(payload,"expectedAppKey");key!=""&&key!=app.AppKey{return errors.New("installed app key changed")}
 if version:=stringField(payload,"expectedVersion");version!=""&&version!=app.Version{return errors.New("installed app version changed")}
 if stringField(payload,"operate")=="upgrade"&&stringField(payload,"targetVersion")!=""{
  detail,err:=resolveAppDetail(ctx,client,endpoint,who,app.AppKey,stringField(payload,"targetVersion"));if err!=nil{return err}
  payload["detailId"],_=json.Marshal(detail)
 }
 for _,key:=range []string{"expectedName","expectedAppKey","expectedVersion","targetVersion"}{delete(payload,key)}
 return nil
}
