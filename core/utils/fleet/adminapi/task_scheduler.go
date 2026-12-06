package adminapi

import(
 "context"
 "errors"
 "sync"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/gin-gonic/gin"
)

func(a API) enqueueScheduledTasks(c *gin.Context){
 if !a.TaskSchedulerEnabled{fail(c,503,"FLEET_SCHEDULER_DISABLED");return}
 var req registry.ScheduledBatchRequest
 if !read(c,&req){return}
 v,e:=a.Store.EnqueueScheduledBatch(c.Request.Context(),actor(c),req);result(c,v,e)
}
func(a API) scheduledTasks(c *gin.Context){
 n,yes:=limit(c);if !yes{return}
 v,e:=a.Store.ScheduledTasks(c.Request.Context(),c.Query("batchId"),c.Query("before"),c.Query("state"),n);result(c,v,e)
}
func(a API) cancelScheduledTask(c *gin.Context){
 result(c,nil,a.Store.CancelScheduledTask(c.Request.Context(),actor(c),c.Param("id")))
}
func(a API) acknowledgeScheduledTask(c *gin.Context){
 var req struct{Confirm bool `json:"confirm"`}
 if !read(c,&req){return}
 if !req.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 result(c,nil,a.Store.AcknowledgeScheduledUnknown(c.Request.Context(),actor(c),c.Param("id")))
}

// All worker lifetimes are tied to Core, not the HTTP request that enqueued
// the job. Fixed per-attempt budgets fit strictly inside the durable lease.
func(a API) RunTaskScheduler(ctx context.Context,report func(error)){
 if a.Store==nil{return}
 var wg sync.WaitGroup
 defer wg.Wait()
 for range registry.TaskSchedulerConcurrency{
  wg.Add(1)
  go func(){defer wg.Done()
   for ctx.Err()==nil{
    err:=a.Store.ExpireScheduledTasks(ctx)
    if err==nil{e:=a.Store.MaterializeTaskPolicy(ctx);if e!=nil&&!errors.Is(e,registry.ErrNotFound)&&!errors.Is(e,registry.ErrStateConflict){err=e}}
    if err==nil{var t registry.ScheduledTask;t,err=a.Store.ClaimScheduledTask(ctx);if err==nil{err=a.executeScheduledTask(ctx,t)}}
    if err!=nil&&!errors.Is(err,registry.ErrNotFound)&&!errors.Is(err,registry.ErrStateConflict)&&ctx.Err()==nil&&report!=nil{report(err)}
    timer:=time.NewTimer(2*time.Second);select{case <-ctx.Done():timer.Stop();return;case <-timer.C:}
   }
  }()
 }
}
func(a API) executeScheduledTask(parent context.Context,t registry.ScheduledTask)(err error){
 state,code:="queued","PREFLIGHT_UNAVAILABLE"
 defer func(){
  ctx,cancel:=context.WithTimeout(context.WithoutCancel(parent),5*time.Second);defer cancel()
  err=errors.Join(err,a.Store.FinishScheduledTask(ctx,t,state,code))
 }()
 ctx,cancel:=context.WithTimeout(parent,55*time.Second);defer cancel()
 preflight,done:=context.WithTimeout(ctx,15*time.Second);defer done()
 n,e:=a.Store.Get(preflight,t.NodeID)
 if errors.Is(e,registry.ErrNotFound)||(e==nil&&(n.State!=registry.Approved||n.ProbeGeneration!=t.Generation)){state,code="rejected","NODE_IDENTITY_CHANGED";return nil}
 if e!=nil{return e}
 _,_,e=a.eligibleNode(preflight,t.NodeID,"docker");if e!=nil{return nil}
 client,ep,e:=a.clientForNode(preflight,n);if e!=nil{return nil}
 defer client.CloseIdleConnections()
 watch,stop:=client.watch(ctx);defer stop()
 listCtx,listDone:=context.WithTimeout(watch,10*time.Second)
 items,e:=fleet.RemoteDockerList(listCtx,client.Client,ep);listDone()
 if e!=nil{return nil}
 found:=false;for _,item:=range items{if item.ID==t.ContainerID{found=true;break}}
 if !found{state,code="rejected","CONTAINER_NOT_FOUND";return nil}
 // Require durable Agent support before dispatch. No silent fallback to the
 // legacy non-idempotent endpoint for newly scheduled jobs.
 if e=fleet.CheckDockerTaskReceipts(preflight,client.Client,ep);e!=nil{code="AGENT_TASK_RECEIPTS_REQUIRED";return nil}
 cp,_,e:=a.LoadCA();if e!=nil{return e}
 if e=a.Store.DispatchScheduledTask(watch,t);e!=nil{return e}
 t.State="dispatching";state,code="unknown","DISPATCH_UNCONFIRMED"
 call,end:=context.WithTimeout(watch,35*time.Second);defer end()
 receipt,e:=fleet.SubmitDockerTask(call,client.Client,ep,cp,t.NodeID,fleet.DockerTaskIntent{ID:t.ID,Action:fleet.ContainerAction{ID:t.ContainerID,Action:t.Action}})
 if e==nil&&receipt.State=="confirmed"{state,code="confirmed",""}else if e==nil{code="AGENT_RECEIPT_UNCONFIRMED"}
 return nil
}

func(a API) createTaskPolicy(c *gin.Context){
 if !a.TaskSchedulerEnabled{fail(c,503,"FLEET_SCHEDULER_DISABLED");return}
 var req registry.ScheduledPolicyRequest
 if !read(c,&req){return}
 v,e:=a.Store.CreateTaskPolicy(c.Request.Context(),actor(c),req);result(c,v,e)
}
func(a API) taskPolicies(c *gin.Context){
 n,yes:=limit(c);if !yes{return}
 v,e:=a.Store.TaskPolicies(c.Request.Context(),c.Query("before"),n);result(c,v,e)
}
func(a API) stopTaskPolicy(c *gin.Context){
 var req struct{Confirm bool `json:"confirm"`}
 if !read(c,&req){return}
 if !req.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 result(c,nil,a.Store.StopTaskPolicy(c.Request.Context(),actor(c),c.Param("id")))
}
