package adminapi

import (
 "context"
 "errors"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
)

func(a API) RunScheduledReconciler(ctx context.Context,report func(error)){
 if a.Store==nil{return}
 after:=""
 for ctx.Err()==nil{
  tasks,e:=a.Store.PendingScheduledProofs(ctx,after,16)
  if e!=nil{if report!=nil&&ctx.Err()==nil{report(e)}}else{
   for _,t:=range tasks{
    if ctx.Err()!=nil{return}
    after=t.ID
    if e=a.reconcileScheduledProof(ctx,t);e!=nil&&!errors.Is(e,registry.ErrStateConflict)&&ctx.Err()==nil&&report!=nil{report(e)}
   }
   if len(tasks)<16{after=""}
  }
  timer:=time.NewTimer(15*time.Second);select{case <-ctx.Done():timer.Stop();return;case <-timer.C:}
 }
}
func(a API) reconcileScheduledProof(parent context.Context,t registry.ScheduledTask)error{
 if t.Action=="release.install"{return a.reconcileReleaseInstall(parent,t)}
 if t.Action=="release.distribute"{return a.reconcileReleaseDistribution(parent,t)}
 if registry.NativeScheduledResource(t.Action)!=""{return a.reconcileNativeScheduledProof(parent,t)}
 ctx,cancel:=context.WithTimeout(parent,8*time.Second);defer cancel()
 n,_,e:=a.eligibleNode(ctx,t.NodeID,"docker");if e!=nil||n.ProbeGeneration!=t.Generation{return nil}
 c,ep,e:=a.clientForNode(ctx,n);if e!=nil{return nil}
 defer c.CloseIdleConnections()
 watch,stop:=c.watch(ctx);defer stop()
 cp,_,e:=a.LoadCA();if e!=nil{return nil}
 r,e:=fleet.QueryDockerTask(watch,c.Client,ep,cp,n.ID,fleet.DockerTaskIntent{ID:t.ID,Action:fleet.ContainerAction{ID:t.ContainerID,Action:t.Action}})
 if e!=nil||r.State!="confirmed"{return nil}
 if watch.Err()!=nil{return watch.Err()}
 return a.Store.ReconcileScheduledProof(watch,t,cp,r)
}
