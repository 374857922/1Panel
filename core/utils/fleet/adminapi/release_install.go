package adminapi

import(
 "context"
 "encoding/json"
 "errors"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/gin-gonic/gin"
)

func(a API)queueReleaseInstall(c *gin.Context){
 if !a.TaskSchedulerEnabled{fail(c,503,"FLEET_SCHEDULER_DISABLED");return}
 var req struct{RequestID string `json:"requestId"`;Targets []string `json:"targets"`;Confirm bool `json:"confirm"`;DistributeFirst bool `json:"distributeFirst"`}
 if !read(c,&req){return}
 // Small rolling maintenance batches; no automatic parallel native upgrade.
 if !req.Confirm||len(req.Targets)==0||len(req.Targets)>4{fail(c,400,"FLEET_INVALID_INPUT");return}
 body,_:=json.Marshal(registry.NativeTaskReference{Digest:c.Param("digest")})
 if _,e:=registry.CanonicalNativeTaskReference("release.install",body);e!=nil{result(c,nil,e);return}
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 m,_,f,e:=cache.OpenVerifiedBundle(c.Request.Context(),c.Param("digest"));if e!=nil{fail(c,409,"FLEET_RELEASE_STAGE_FAILED");return};f.Close()
 if m.CheckRolloutCore(fleet.FleetReleaseVersion)!=nil{fail(c,409,"RELEASE_COMPATIBILITY_BLOCKED");return}
 batch:=registry.ScheduledBatchRequest{RequestID:req.RequestID,Action:"release.install",Confirm:true,Sequential:true,DistributeFirst:req.DistributeFirst}
 for _,id:=range req.Targets{batch.Targets=append(batch.Targets,registry.ScheduledTarget{NodeID:id,Body:body})}
 rows,e:=a.Store.EnqueueScheduledBatch(c.Request.Context(),actor(c),batch)
 if e!=nil{result(c,nil,e);return}
 ok(c,gin.H{"batchId":req.RequestID,"version":m.Version,"tasks":rows})
}
func localUpgradeQueue()(fleet.UpgradeQueue,error){
 if fleet.Env("UPDATER_ENABLED")!="true"{return fleet.UpgradeQueue{},fleet.ErrReleaseInvalid}
 cache,e:=releaseCache();if e!=nil{return fleet.UpgradeQueue{},e}
 return fleet.LoadUpgradeQueue("core",cache)
}
func(a API)localReleaseJobs(c *gin.Context){
 q,e:=localUpgradeQueue();if e!=nil{fail(c,503,"FLEET_UPDATER_UNAVAILABLE");return}
 rows,e:=q.List();if e!=nil{fail(c,409,"FLEET_UPDATER_STATE_UNAVAILABLE");return};ok(c,rows)
}
func(a API)queueLocalReleaseInstall(c *gin.Context){
 var req fleet.UpgradeJobRequest
 if !read(c,&req){return}
 if req.Digest!=c.Param("digest")||!req.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 q,e:=localUpgradeQueue();if e!=nil{fail(c,503,"FLEET_UPDATER_UNAVAILABLE");return}
 if existing,e:=q.Get(req.ID);e==nil{if existing.Digest!=req.Digest{fail(c,409,"FLEET_LOCAL_UPGRADE_REFUSED");return};ok(c,existing);return}
 if e=a.Store.UpgradeSchedulerIdle(c.Request.Context());e!=nil{fail(c,409,"FLEET_SCHEDULER_NOT_DRAINED");return}
 j,e:=q.Enqueue(c.Request.Context(),req);if e!=nil{fail(c,409,"FLEET_LOCAL_UPGRADE_REFUSED");return}
 ok(c,j)
}

func(a API)executeReleaseInstall(parent context.Context,t registry.ScheduledTask)(err error){
 state,code:="queued","UPDATER_PREFLIGHT_UNAVAILABLE"
 defer func(){
  ctx,cancel:=context.WithTimeout(context.WithoutCancel(parent),5*time.Second);defer cancel()
  err=errors.Join(err,a.Store.FinishScheduledTask(ctx,t,state,code))
 }()
 var ref registry.NativeTaskReference
 if _,e:=registry.CanonicalNativeTaskReference(t.Action,t.Body);e!=nil||json.Unmarshal(t.Body,&ref)!=nil{state,code="rejected","INVALID_RELEASE_REFERENCE";return nil}
 ctx,cancel:=context.WithTimeout(parent,45*time.Minute);defer cancel()
 n,e:=a.Store.Get(ctx,t.NodeID)
 if errors.Is(e,registry.ErrNotFound)||(e==nil&&(n.State!=registry.Approved||n.ProbeGeneration!=t.Generation)){state,code="rejected","NODE_IDENTITY_CHANGED";return nil}
 if e!=nil{return e}
 cache,e:=releaseCache();if e!=nil{return nil}
 pre,end:=context.WithTimeout(ctx,45*time.Second);defer end()
 m,_,f,e:=cache.OpenVerifiedBundle(pre,ref.Digest);if e!=nil{return nil};f.Close()
 client,ep,e:=a.clientForNode(pre,n);if e!=nil{return nil};defer client.CloseIdleConnections()
 watch,stop:=client.watch(ctx);defer stop()
 h,e:=fleet.ProbeHealth(pre,client.Client,ep,n.ID);if e!=nil{return nil}
 current:=fleet.HealthReleaseVersion(h)
 if m.CheckRollout(fleet.FleetReleaseVersion,current)!=nil{state,code="rejected","RELEASE_COMPATIBILITY_BLOCKED";return nil}
 if e=fleet.RemoteUpgradeReady(pre,client.Client,ep);e!=nil{return nil}
 got,e:=fleet.RemoteReleaseProof(pre,client.Client,ep,m.SHA256)
 if e!=nil||!got.SameBundle(m){code="DISTRIBUTE_VERIFIED_PACKAGE_FIRST";return nil}
 if e=a.Store.DispatchScheduledTask(watch,t);e!=nil{return e}
 t.State="dispatching";state,code="unknown","NATIVE_UPGRADE_UNCONFIRMED"
 poll,stopPoll:=context.WithCancel(watch)
 hb:=make(chan struct{});owned:=t
 go func(){defer close(hb);tick:=time.NewTicker(20*time.Second);defer tick.Stop();for{select{
 case <-poll.Done():return
 case <-tick.C:
  beat,end:=context.WithTimeout(poll,5*time.Second);e:=a.Store.RenewScheduledClaim(beat,owned);end();if e!=nil{stopPoll();return}
 }}}()
 defer func(){stopPoll();<-hb}()
 req:=fleet.UpgradeJobRequest{ID:t.ID,Digest:ref.Digest,Confirm:true}
 call,end:=context.WithTimeout(poll,35*time.Second)
 _,_=fleet.RemoteUpgradeJob(call,client.Client,ep,req,true);end()
 // Do not submit again even if the response vanished when the Agent stopped.
 // The independent journal survives the service restart; poll only GET.
 for poll.Err()==nil{
  query,end:=context.WithTimeout(poll,12*time.Second)
  j,e:=fleet.RemoteUpgradeJob(query,client.Client,ep,req,false)
  if e==nil{
   if e=a.Store.RecordReleaseProgress(poll,t,j.State,0,0);e!=nil{end();return e}
   switch j.State{
   case "rejected","rolled_back":
    end();state,code="rejected","UPDATER_"+j.State;return nil
   case "unknown":
    end();return nil
   case "confirmed":
    if j.Revision==m.Revision&&j.Version==m.Version&&a.releaseNodeHealthy(query,client,ep,n.ID,m.Revision,t.Actor){
     end();state,code="confirmed","UPDATER_AND_PINNED_HEALTH_VERIFIED";return nil
    }
   }
  }
  end()
  tick:=time.NewTimer(10*time.Second);select{case <-poll.Done():tick.Stop();return nil;case <-tick.C:}
 }
 return nil
}
func(a API)releaseNodeHealthy(ctx context.Context,c *managedNodeClient,ep fleet.AgentEndpoint,node,revision,who string)bool{
 h,e:=fleet.ProbeHealth(ctx,c.Client,ep,node)
 if e!=nil||h.BuildRevision!=revision{return false}
 _,e=readUpgradeNativeVersion(ctx,c.Client,ep,who);return e==nil
}
func(a API)reconcileReleaseInstall(parent context.Context,t registry.ScheduledTask)error{
 var ref registry.NativeTaskReference
 if _,e:=registry.CanonicalNativeTaskReference(t.Action,t.Body);e!=nil||json.Unmarshal(t.Body,&ref)!=nil{return nil}
 ctx,cancel:=context.WithTimeout(parent,30*time.Second);defer cancel()
 n,e:=a.Store.Get(ctx,t.NodeID);if e!=nil||n.State!=registry.Approved||n.ProbeGeneration!=t.Generation{return nil}
 cache,e:=releaseCache();if e!=nil{return nil}
 m,_,f,e:=cache.OpenVerifiedBundle(ctx,ref.Digest);if e!=nil{return nil};f.Close()
 c,ep,e:=a.clientForNode(ctx,n);if e!=nil{return nil};defer c.CloseIdleConnections()
 watch,stop:=c.watch(ctx);defer stop()
 j,e:=fleet.RemoteUpgradeJob(watch,c.Client,ep,fleet.UpgradeJobRequest{ID:t.ID,Digest:ref.Digest},false)
 if e!=nil||watch.Err()!=nil{return nil}
 if j.State=="rejected"||j.State=="rolled_back"{return a.Store.ReconcileNativeScheduledProof(watch,t,"rejected")}
 if j.State=="confirmed"&&j.Version==m.Version&&j.Revision==m.Revision&&a.releaseNodeHealthy(watch,c,ep,n.ID,m.Revision,t.Actor){
  return a.Store.ReconcileNativeScheduledProof(watch,t,"confirmed")
 }
 return nil
}

func(a API)localReleaseEvents(c *gin.Context){
 q,e:=localUpgradeQueue();if e!=nil{fail(c,503,"FLEET_UPDATER_UNAVAILABLE");return}
 rows,e:=q.Events(c.Param("id"));if e!=nil{fail(c,409,"FLEET_UPDATER_EVENTS_UNAVAILABLE");return};ok(c,rows)
}
