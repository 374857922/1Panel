package registry

import (
 "context"
 "errors"
 "fmt"
 "strings"
 "sync"
 "testing"
 "time"

 "github.com/google/uuid"
 "gorm.io/gorm"
)

func schedulerFixture(t *testing.T)(*Management,[]Node,*time.Time){
 t.Helper()
 s,db,csr:=setup(t)
 for _,migrate:=range []func(*gorm.DB)error{MigrateManagement,MigrateOperations,MigrateTaskScheduler,MigrateTaskPolicies}{if err:=migrate(db);err!=nil{t.Fatal(err)}}
 now:=s.now()
 s.now=func()time.Time{return now}
 m:=&Management{store:s}
 nodes:=make([]Node,0,6)
 for i:=0;i<6;i++{
  v,e:=m.Issue(context.Background(),"admin",fmt.Sprintf("edge-%d",i),fmt.Sprintf("https://10.0.0.%d:9443",i+2),time.Minute);if e!=nil{t.Fatal(e)}
  n,e:=m.Consume(context.Background(),"admin",v.Token,csr);if e!=nil{t.Fatal(e)}
  if e=m.Approve(context.Background(),"admin",n.ID,n.CSRFingerprint);e!=nil{t.Fatal(e)}
  nodes=append(nodes,n)
 }
 return m,nodes,&now
}

func TestSchedulerDurableClaims(t *testing.T){
 m,nodes,now:=schedulerFixture(t)
 ctx:=context.Background()
 req:=ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"restart",Targets:[]ScheduledTarget{{NodeID:nodes[0].ID,ContainerID:strings.Repeat("a",64)},{NodeID:nodes[0].ID,ContainerID:strings.Repeat("b",64)}}}
 tasks,e:=m.EnqueueScheduledBatch(ctx,"admin",req);if e!=nil||len(tasks)!=2{t.Fatal("enqueue",e)}
 // Reconstruct the manager with the same persisted DB after a restart.
 m=&Management{store:&Store{db:m.store.db,now:func()time.Time{return *now}}}
 retry,e:=m.EnqueueScheduledBatch(ctx,"admin",req);if e!=nil||len(retry)!=2{t.Fatal("idempotency",e)}
 req.Action="stop"
 if _,e=m.EnqueueScheduledBatch(ctx,"admin",req);!errors.Is(e,ErrStateConflict){t.Fatal("changed request accepted",e)}
 first,e:=m.ClaimScheduledTask(ctx);if e!=nil{t.Fatal(e)}
 if _,e=m.ClaimScheduledTask(ctx);!errors.Is(e,ErrNotFound){t.Fatal("same-node parallel claim",e)}
 *now=now.Add(TaskClaimTTL+time.Second)
 if e=m.ExpireScheduledTasks(ctx);e!=nil{t.Fatal(e)}
 if e=m.DispatchScheduledTask(ctx,first);!errors.Is(e,ErrStateConflict){t.Fatal("stale worker dispatched",e)}
 second,e:=m.ClaimScheduledTask(ctx);if e!=nil{t.Fatal(e)}
 if e=m.DispatchScheduledTask(ctx,second);e!=nil{t.Fatal(e)}
 second.State="dispatching"
 *now=now.Add(TaskClaimTTL+time.Second)
 if e=m.ExpireScheduledTasks(ctx);e!=nil{t.Fatal(e)}
 if _,e=m.ClaimScheduledTask(ctx);!errors.Is(e,ErrNotFound){t.Fatal("unknown outcome did not quarantine lane",e)}
 if e=m.FinishScheduledTask(ctx,second,"confirmed","");!errors.Is(e,ErrStateConflict){t.Fatal("stale result overwrote unknown",e)}
 op,e:=m.Operation(ctx,second.NodeID,second.ID);if e!=nil||op.State!="unknown"{t.Fatal("operation journal mismatch",op,e)}
 if e=m.AcknowledgeScheduledUnknown(ctx,"admin",second.ID);e!=nil{t.Fatal(e)}
 third,e:=m.ClaimScheduledTask(ctx);if e!=nil||third.ID==second.ID{t.Fatal("dispatch replayed",e)}
 if e=m.CancelScheduledTask(ctx,"admin",third.ID);e!=nil{t.Fatal(e)}
 if e=m.DispatchScheduledTask(ctx,third);!errors.Is(e,ErrStateConflict){t.Fatal("cancelled claim dispatched",e)}
}
func TestSchedulerConcurrentGlobalCap(t *testing.T){
 m,nodes,now:=schedulerFixture(t);ctx:=context.Background()
 req:=ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"start"}
 at:=now.Add(time.Minute);req.RunAt=&at
 for _,n:=range nodes{req.Targets=append(req.Targets,ScheduledTarget{NodeID:n.ID,ContainerID:strings.Repeat("a",64)})}
 if _,e:=m.EnqueueScheduledBatch(ctx,"admin",req);e!=nil{t.Fatal(e)}
 if _,e:=m.ClaimScheduledTask(ctx);!errors.Is(e,ErrNotFound){t.Fatal("future task ran early",e)}
 *now=at
 var wg sync.WaitGroup
 results:=make(chan ScheduledTask,16)
 for range 16{wg.Add(1);go func(){defer wg.Done();v,e:=m.ClaimScheduledTask(ctx);if e==nil{results<-v}else if !errors.Is(e,ErrNotFound){t.Error(e)}}()}
 wg.Wait();close(results)
 seen:=map[string]bool{}
 for v:=range results{if seen[v.NodeID]{t.Fatal("duplicate lane")};seen[v.NodeID]=true}
 if len(seen)!=TaskSchedulerConcurrency{t.Fatalf("global cap: %d",len(seen))}
}
