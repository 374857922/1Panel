package adminapi

import(
 "context"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/gin-gonic/gin"
)

// This endpoint distributes complete verified packages; it never activates
// binaries or stops services. The node's independent key is checked again.
func(a API)distributeRelease(c *gin.Context){
 var req struct{Targets []string `json:"targets"`;Confirm bool `json:"confirm"`}
 if !read(c,&req){return}
 if !req.Confirm||len(req.Targets)==0||len(req.Targets)>16{fail(c,400,"FLEET_INVALID_INPUT");return}
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 id:=c.Param("digest")
 ctx:=c.Request.Context()
 m,raw,f,e:=cache.OpenVerifiedBundle(ctx,id);if e!=nil{fail(c,409,"FLEET_RELEASE_STAGE_FAILED");return};defer f.Close()
 nodes:=make([]registry.Node,0,len(req.Targets));seen:=map[string]bool{}
 for _,nodeID:=range req.Targets{
  if seen[nodeID]{fail(c,400,"FLEET_INVALID_INPUT");return};seen[nodeID]=true
  n,e:=a.Store.Get(ctx,nodeID);if e!=nil||n.State!=registry.Approved{fail(c,409,"FLEET_NODE_UNAVAILABLE");return}
  nodes=append(nodes,n)
 }
 out:=make([]batchActionResult,len(nodes))
 for i,n:=range nodes{out[i]=batchActionResult{NodeID:n.ID,State:"not_attempted"}}
 for i,n:=range nodes{
  if ctx.Err()!=nil{break}
  if _,e=f.Seek(0,0);e!=nil{break}
  res:=batchActionResult{NodeID:n.ID,State:"unknown",Code:"RELEASE_DISTRIBUTION_UNCONFIRMED"}
  client,ep,e:=a.clientForNode(ctx,n)
  if e==nil{
   watch,stop:=client.watch(ctx)
   probe,end:=context.WithTimeout(watch,10*time.Second)
   _,e=fleet.RemoteReleaseInventory(probe,client.Client,ep);end()
   if e!=nil{res.State="rejected";res.Code="NODE_RELEASE_CACHE_UNAVAILABLE"}else{
    call,end:=context.WithTimeout(watch,15*time.Minute)
    e=fleet.RemoteImportRelease(call,client.Client,ep,m,raw,f);end()
    if e==nil{res.State="confirmed";res.Code="VERIFIED_PACKAGE_CACHED"}
   }
   stop();client.CloseIdleConnections()
  }
  out[i]=res
 }
 ok(c,out)
}
