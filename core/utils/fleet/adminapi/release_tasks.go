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

func(a API)queueReleaseDistribution(c *gin.Context){
 if !a.TaskSchedulerEnabled{fail(c,503,"FLEET_SCHEDULER_DISABLED");return}
 var req struct{RequestID string `json:"requestId"`;Targets []string `json:"targets"`;Confirm bool `json:"confirm"`}
 if !read(c,&req){return}
 if !req.Confirm||len(req.Targets)==0||len(req.Targets)>16{fail(c,400,"FLEET_INVALID_INPUT");return}
 body,_:=json.Marshal(registry.NativeTaskReference{Digest:c.Param("digest")})
 if _,e:=registry.CanonicalNativeTaskReference("release.distribute",body);e!=nil{result(c,nil,e);return}
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 m,_,f,e:=cache.OpenVerifiedBundle(c.Request.Context(),c.Param("digest"));if e!=nil{fail(c,409,"FLEET_RELEASE_STAGE_FAILED");return};f.Close()
 batch:=registry.ScheduledBatchRequest{RequestID:req.RequestID,Action:"release.distribute",Confirm:true}
 for _,id:=range req.Targets{batch.Targets=append(batch.Targets,registry.ScheduledTarget{NodeID:id,Body:body})}
 rows,e:=a.Store.EnqueueScheduledBatch(c.Request.Context(),actor(c),batch)
 if e!=nil{result(c,nil,e);return}
 ok(c,gin.H{"batchId":req.RequestID,"version":m.Version,"tasks":rows})
}

func(a API)executeReleaseDistribution(parent context.Context,t registry.ScheduledTask)(err error){
 state,code:="queued","RELEASE_PREFLIGHT_UNAVAILABLE"
 defer func(){
  ctx,cancel:=context.WithTimeout(context.WithoutCancel(parent),5*time.Second);defer cancel()
  err=errors.Join(err,a.Store.FinishScheduledTask(ctx,t,state,code))
 }()
 var ref registry.NativeTaskReference
 if _,e:=registry.CanonicalNativeTaskReference(t.Action,t.Body);e!=nil||json.Unmarshal(t.Body,&ref)!=nil{state,code="rejected","INVALID_RELEASE_REFERENCE";return nil}
 ctx,cancel:=context.WithTimeout(parent,20*time.Minute);defer cancel()
 n,e:=a.Store.Get(ctx,t.NodeID)
 if errors.Is(e,registry.ErrNotFound)||(e==nil&&(n.State!=registry.Approved||n.ProbeGeneration!=t.Generation)){state,code="rejected","NODE_IDENTITY_CHANGED";return nil}
 if e!=nil{return e}
 cache,e:=releaseCache();if e!=nil{return nil}
 pre,end:=context.WithTimeout(ctx,45*time.Second);defer end()
 m,raw,f,e:=cache.OpenVerifiedBundle(pre,ref.Digest);if e!=nil{return nil};defer f.Close()
 client,ep,e:=a.clientForNode(pre,n);if e!=nil{return nil};defer client.CloseIdleConnections()
 watch,stop:=client.watch(ctx);defer stop()
 probe,done:=context.WithTimeout(watch,10*time.Second)
 _,e=fleet.RemoteReleaseInventory(probe,client.Client,ep);done()
 if e!=nil{return nil}
 if e=a.Store.DispatchScheduledTask(watch,t);e!=nil{return e}
 t.State="dispatching";state,code="unknown","RELEASE_DISTRIBUTION_UNCONFIRMED"
 poll,stopPoll:=context.WithCancel(watch)
 heartbeatDone:=make(chan struct{})
 owned:=t
 go func(){
  defer close(heartbeatDone)
  tick:=time.NewTicker(20*time.Second);defer tick.Stop()
  for{select{
  case <-poll.Done():return
  case <-tick.C:
   beat,end:=context.WithTimeout(poll,5*time.Second)
   e:=a.Store.RenewScheduledClaim(beat,owned);end()
   if e!=nil{stopPoll();return}
  }}
 }()
 defer func(){stopPoll();<-heartbeatDone}()
 // A complete rehash on the node proves an earlier import was durable.
 proof,qend:=context.WithTimeout(poll,30*time.Second)
 got,e:=fleet.RemoteReleaseProof(proof,client.Client,ep,m.SHA256);qend()
 if e==nil&&got.Revision==m.Revision&&got.Version==m.Version{
  if e=a.Store.RecordReleaseProgress(poll,t,"verified",m.Size,m.Size);e!=nil{return e}
  state,code="confirmed","VERIFIED_PACKAGE_CACHED";return nil
 }
 if poll.Err()!=nil{return nil}
 call,end:=context.WithTimeout(poll,15*time.Minute);defer end()
 supported,e:=fleet.RemoteResumeSupported(call,client.Client,ep)
 if e!=nil{return nil}
 if supported{
  e=fleet.RemoteResumeRelease(call,client.Client,ep,m,raw,f,func(offset,total int64)error{return a.Store.RecordReleaseProgress(poll,t,"transferring",total,offset)})
 }else{e=fleet.RemoteImportRelease(call,client.Client,ep,m,raw,f)}
 if e==nil{
  if e=a.Store.RecordReleaseProgress(poll,t,"verified",m.Size,m.Size);e!=nil{return e}
  state,code="confirmed","VERIFIED_PACKAGE_CACHED"
 }else{state,code="queued","RELEASE_TRANSFER_RETRY"}
 return nil
}

func(a API)reconcileReleaseDistribution(parent context.Context,t registry.ScheduledTask)error{
 var ref registry.NativeTaskReference
 if _,e:=registry.CanonicalNativeTaskReference(t.Action,t.Body);e!=nil||json.Unmarshal(t.Body,&ref)!=nil{return nil}
 ctx,cancel:=context.WithTimeout(parent,30*time.Second);defer cancel()
 n,e:=a.Store.Get(ctx,t.NodeID);if e!=nil||n.State!=registry.Approved||n.ProbeGeneration!=t.Generation{return nil}
 cache,e:=releaseCache();if e!=nil{return nil}
 m,_,f,e:=cache.OpenVerifiedBundle(ctx,ref.Digest);if e!=nil{return nil};f.Close()
 client,ep,e:=a.clientForNode(ctx,n);if e!=nil{return nil};defer client.CloseIdleConnections()
 watch,stop:=client.watch(ctx);defer stop()
 got,e:=fleet.RemoteReleaseProof(watch,client.Client,ep,m.SHA256)
 if e!=nil||got.Version!=m.Version||got.Revision!=m.Revision||watch.Err()!=nil{return nil}
 return a.Store.ReconcileNativeScheduledProof(watch,t,"confirmed")
}
