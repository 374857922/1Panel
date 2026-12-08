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
 "github.com/1Panel-dev/1Panel/core/utils/fleet"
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

func TestScheduledReceiptProof(t *testing.T){
 m,nodes,now:=schedulerFixture(t)
 ctx:=context.Background()
 req:=ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"restart",Targets:[]ScheduledTarget{{NodeID:nodes[0].ID,ContainerID:strings.Repeat("a",64)}}}
 if _,e:=m.EnqueueScheduledBatch(ctx,"admin",req);e!=nil{t.Fatal(e)}
 task,e:=m.ClaimScheduledTask(ctx);if e!=nil{t.Fatal(e)}
 *now=now.Add(30*time.Second)
 if e=m.RenewScheduledClaim(ctx,task);e!=nil{t.Fatal(e)}
 if e=m.DispatchScheduledTask(ctx,task);e!=nil{t.Fatal(e)}
 task.State="dispatching"
 if e=m.FinishScheduledTask(ctx,task,"unknown","LOST_RESPONSE");e!=nil{t.Fatal(e)}
 list,e:=m.PendingScheduledProofs(ctx,"",100);if e!=nil||len(list)!=1{t.Fatal("missing unknown task",e)}
 cp:=uuid.NewString()
 r:=fleet.DockerTaskReceipt{Intent:fleet.DockerTaskIntent{ID:task.ID,Action:fleet.ContainerAction{ID:task.ContainerID,Action:task.Action}},ControlPlaneID:cp,NodeID:task.NodeID,State:"confirmed",StartedAt:*now,FinishedAt:now}
 bad:=r;bad.Intent.Action.Action="stop"
 if e=m.ReconcileScheduledProof(ctx,list[0],cp,bad);!errors.Is(e,ErrInvalidInput){t.Fatal("wrong receipt accepted",e)}
 if e=m.ReconcileScheduledProof(ctx,list[0],cp,r);e!=nil{t.Fatal(e)}
 op,e:=m.Operation(ctx,task.NodeID,task.ID);if e!=nil||op.State!="confirmed"{t.Fatal("operation not reconciled",op,e)}
 list,e=m.PendingScheduledProofs(ctx,"",100);if e!=nil||len(list)!=0{t.Fatal("resolved task still pending",e)}
 if e=m.ReconcileScheduledProof(ctx,task,cp,r);!errors.Is(e,ErrStateConflict){t.Fatal("double proof accepted",e)}
}

func TestSchedulerHeartbeatFencing(t *testing.T){
 m,nodes,now:=schedulerFixture(t);ctx:=context.Background()
 req:=ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"restart",Targets:[]ScheduledTarget{{NodeID:nodes[0].ID,ContainerID:strings.Repeat("c",64)}}}
 if _,e:=m.EnqueueScheduledBatch(ctx,"admin",req);e!=nil{t.Fatal(e)}
 task,e:=m.ClaimScheduledTask(ctx);if e!=nil{t.Fatal(e)}
 if e=m.DispatchScheduledTask(ctx,task);e!=nil{t.Fatal(e)}
 task.State="dispatching"
 *now=now.Add(60*time.Second)
 if e=m.RenewScheduledClaim(ctx,task);e!=nil{t.Fatal(e)}
 *now=now.Add(40*time.Second)
 if e=m.ExpireScheduledTasks(ctx);e!=nil{t.Fatal(e)}
 rows,e:=m.ScheduledTasks(ctx,req.RequestID,"","",100);if e!=nil||len(rows)!=1||rows[0].State!="dispatching"{t.Fatal("renewed claim expired early",rows,e)}
 if e=m.SetEnabled(ctx,"admin",task.NodeID,false);e!=nil{t.Fatal(e)}
 if e=m.RenewScheduledClaim(ctx,task);!errors.Is(e,ErrStateConflict){t.Fatal("disabled node retained heartbeat",e)}
 *now=now.Add(51*time.Second)
 if e=m.FinishScheduledTask(ctx,task,"confirmed","");!errors.Is(e,ErrStateConflict){t.Fatal("expired worker settled before sweeper",e)}
 if e=m.RenewScheduledClaim(ctx,task);!errors.Is(e,ErrStateConflict){t.Fatal("expired worker renewed",e)}
 if e=m.ExpireScheduledTasks(ctx);e!=nil{t.Fatal(e)}
 rows,e=m.ScheduledTasks(ctx,req.RequestID,"","",100);if e!=nil||rows[0].State!="unknown"{t.Fatal("expired dispatch was not quarantined",rows,e)}
}

func TestNativeScheduledReferencesAndOrdering(t *testing.T){
 m,nodes,_:=schedulerFixture(t);ctx:=context.Background()
 req:=ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"app.operate",Confirm:true,Sequential:true}
 body:=[]byte("{\"installId\":1,\"operate\":\"upgrade\",\"expectedName\":\"redis\",\"expectedAppKey\":\"redis\",\"expectedVersion\":\"7.0\",\"targetVersion\":\"7.2\"}")
 req.Targets=[]ScheduledTarget{{NodeID:nodes[0].ID,Body:body},{NodeID:nodes[1].ID,Body:body}}
 tasks,e:=m.EnqueueScheduledBatch(ctx,"admin",req);if e!=nil||len(tasks)!=2{t.Fatal("native enqueue",e)}
 if tasks[1].DependsOn!=tasks[0].ID{t.Fatal("dependency missing")}
 first,e:=m.ClaimScheduledTask(ctx);if e!=nil||first.ID!=tasks[0].ID{t.Fatal("out of order",e)}
 if _,e=m.ClaimScheduledTask(ctx);!errors.Is(e,ErrNotFound){t.Fatal("successor claimed before proof",e)}
 if e=m.DispatchScheduledTask(ctx,first);e!=nil{t.Fatal(e)}
 first.State="dispatching"
 if e=m.FinishScheduledTask(ctx,first,"unknown","LOST_RESPONSE");e!=nil{t.Fatal(e)}
 if _,e=m.ClaimScheduledTask(ctx);!errors.Is(e,ErrNotFound){t.Fatal("unknown predecessor bypassed",e)}
 if e=m.ReconcileNativeScheduledProof(ctx,first,"confirmed");e!=nil{t.Fatal(e)}
 next,e:=m.ClaimScheduledTask(ctx);if e!=nil||next.ID!=tasks[1].ID{t.Fatal("successor not released",e)}
 op,e:=m.Operation(ctx,first.NodeID,first.ID);if e!=nil||op.State!="confirmed"||op.ResourceID!=first.ID||op.ResourceType!="app"{t.Fatal("native operation not reconciled",op,e)}
}
func TestReleaseRolloutSerialDistributionAndFailure(t *testing.T) {
	m, nodes, _ := schedulerFixture(t)
	ctx := context.Background()
	body := []byte(`{"digest":"` + strings.Repeat("a", 64) + `"}`)
	req := ScheduledBatchRequest{RequestID: uuid.NewString(), Action: "release.install", Confirm: true, Sequential: true, DistributeFirst: true,
		Targets: []ScheduledTarget{{NodeID: nodes[0].ID, Body: body}, {NodeID: nodes[1].ID, Body: body}}}
	tasks, err := m.EnqueueScheduledBatch(ctx, "admin", req)
	if err != nil || len(tasks) != 4 {
		t.Fatal("rollout must persist both transfer and install for each node", err)
	}
	retry, err := m.EnqueueScheduledBatch(ctx, "admin", req)
	if err != nil || len(retry) != 4 {
		t.Fatal("retry must return original persisted tasks", err)
	}
	req.DistributeFirst = false
	if _, err := m.EnqueueScheduledBatch(ctx, "admin", req); !errors.Is(err, ErrStateConflict) {
		t.Fatal("changed retry was admitted", err)
	}
	transfer, err := m.ClaimScheduledTask(ctx)
	if err != nil || transfer.Action != "release.distribute" || transfer.NodeID != nodes[0].ID {
		t.Fatal("first transfer was not admitted in order", err)
	}
	if _, err := m.ClaimScheduledTask(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal("install or subsequent node admitted before transfer verified", err)
	}
	if err := m.DispatchScheduledTask(ctx, transfer); err != nil { t.Fatal(err) }
	transfer.State = "dispatching"
	if err := m.FinishScheduledTask(ctx, transfer, "confirmed", "VERIFIED_PACKAGE_CACHED"); err != nil { t.Fatal(err) }
	installation, err := m.ClaimScheduledTask(ctx)
	if err != nil || installation.Action != "release.install" || installation.NodeID != nodes[0].ID { t.Fatal("first install did not follow its transfer", err) }
	if err := m.DispatchScheduledTask(ctx, installation); err != nil { t.Fatal(err) }
	installation.State = "dispatching"
	if err := m.FinishScheduledTask(ctx, installation, "unknown", "LOST_RESPONSE"); err != nil { t.Fatal(err) }
	if _, err := m.ClaimScheduledTask(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal("next node admitted despite uncertain previous installation", err)
	}
	if err := m.ReconcileNativeScheduledProof(ctx, installation, "confirmed"); err != nil { t.Fatal(err) }
	next, err := m.ClaimScheduledTask(ctx)
	if err != nil || next.Action != "release.distribute" || next.NodeID != nodes[1].ID {
		t.Fatal("next node did not wait for confirmed predecessor", err)
	}
	if err := m.FinishScheduledTask(ctx, next, "rejected", "TRANSFER_FAILED"); err != nil { t.Fatal(err) }
	if err := m.ExpireScheduledTasks(ctx); err != nil { t.Fatal(err) }
	rows, err := m.ScheduledTasks(ctx, req.RequestID, "", "", 10)
	if err != nil { t.Fatal(err) }
	for _, row := range rows {
		if row.NodeID == nodes[1].ID && row.Action == "release.install" {
			if row.State != "rejected" || row.Code != "DEPENDENCY_FAILED" { t.Fatal(row.State, row.Code) }
			return
		}
	}
	t.Fatal("failed node install was not retained in task history")
}

func TestNativeReferencesRejectSecrets(t *testing.T){
 for _,tc:=range []struct{action,body string}{
  {"app.install","{\"name\":\"redis\",\"appKey\":\"redis\",\"version\":\"7\",\"params\":{\"password\":\"secret\"}}"},
  {"compose.create","{\"name\":\"x\",\"from\":\"edit\",\"file\":\"secret\"}"},
  {"backup.create","{\"type\":\"app\",\"name\":\"x\",\"secret\":\"secret\"}"},
  {"backup.restore","{\"type\":\"app\",\"name\":\"x\",\"file\":\"backup.tar\",\"downloadAccountID\":1}"},
  {"app.operate","{\"installId\":1,\"operate\":\"delete\"}"},
 }{if _,e:=CanonicalNativeTaskReference(tc.action,[]byte(tc.body));!errors.Is(e,ErrInvalidInput){t.Fatal("unsafe reference accepted",tc.action,e)}}
}
func TestRecurringNativeBackup(t *testing.T){
 m,nodes,_:=schedulerFixture(t);ctx:=context.Background()
 req:=ScheduledPolicyRequest{RequestID:uuid.NewString(),Action:"backup.create",Confirm:true,IntervalSeconds:3600,Targets:[]ScheduledTarget{{NodeID:nodes[0].ID,Body:[]byte("{\"type\":\"app\",\"name\":\"redis\"}")}}}
 p,e:=m.CreateTaskPolicy(ctx,"admin",req);if e!=nil{t.Fatal(e)}
 if e=m.MaterializeTaskPolicy(ctx);e!=nil{t.Fatal(e)}
 policies,e:=m.TaskPolicies(ctx,"",100);if e!=nil||len(policies)!=1||policies[0].ID!=p.ID||policies[0].LastBatchID==""{t.Fatal("native backup policy missing",e)}
 task,e:=m.ClaimScheduledTask(ctx);if e!=nil||task.Action!="backup.create"||len(task.Body)==0{t.Fatal("backup not materialized",e)}
}

func TestScheduledGraphAndPriority(t *testing.T){
 m,nodes,_:=schedulerFixture(t);ctx:=context.Background()
 req:=ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"start",Targets:[]ScheduledTarget{
  {NodeID:nodes[0].ID,ContainerID:strings.Repeat("a",64),After:[]int{1}},
  {NodeID:nodes[1].ID,ContainerID:strings.Repeat("b",64),After:[]int{0}},
 }}
 if _,e:=m.EnqueueScheduledBatch(ctx,"admin",req);!errors.Is(e,ErrInvalidInput){t.Fatal("cycle accepted",e)}
 req.Targets[0].After=nil
 req.Targets=append(req.Targets,ScheduledTarget{NodeID:nodes[2].ID,ContainerID:strings.Repeat("c",64),After:[]int{0,1}})
 low,e:=m.EnqueueScheduledBatch(ctx,"admin",req);if e!=nil{t.Fatal(e)}
 high,e:=m.EnqueueScheduledBatch(ctx,"admin",ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"start",Priority:5,Targets:[]ScheduledTarget{{NodeID:nodes[3].ID,ContainerID:strings.Repeat("d",64)}}});if e!=nil{t.Fatal(e)}
 first,e:=m.ClaimScheduledTask(ctx);if e!=nil||first.ID!=high[0].ID{t.Fatal("priority ignored",e)}
 root,e:=m.ClaimScheduledTask(ctx);if e!=nil||root.ID!=low[0].ID{t.Fatal("dependency ignored",e)}
 if e=m.CancelScheduledTask(ctx,"admin",root.ID);e!=nil{t.Fatal(e)}
 for range 3{if e=m.ExpireScheduledTasks(ctx);e!=nil{t.Fatal(e)}}
 rows,e:=m.ScheduledTasks(ctx,req.RequestID,"","",100);if e!=nil||len(rows)!=3{t.Fatal(e)}
 for _,row:=range rows{if row.ID!=root.ID&&(row.State!="rejected"||row.Code!="DEPENDENCY_FAILED"){t.Fatal("dependency failure not propagated",row)}}
}

func TestFileSchedulerSharedNodeLanes(t *testing.T){
 m,nodes,_:=schedulerFixture(t);ctx:=context.Background()
 if e:=MigrateFileJobs(m.store.db);e!=nil{t.Fatal(e)}
 a,e:=m.Get(ctx,nodes[0].ID);if e!=nil{t.Fatal(e)}
 b,e:=m.Get(ctx,nodes[1].ID);if e!=nil{t.Fatal(e)}
 req:=ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"restart",Targets:[]ScheduledTarget{{NodeID:a.ID,ContainerID:strings.Repeat("e",64)},{NodeID:b.ID,ContainerID:strings.Repeat("f",64)}}}
 if _,e=m.EnqueueScheduledBatch(ctx,"admin",req);e!=nil{t.Fatal(e)}
 job,e:=m.EnqueueFileJob(ctx,"admin",a,b,"/tmp/data","/tmp/dst",false,1);if e!=nil{t.Fatal(e)}
 running,e:=m.ClaimFileJob(ctx);if e!=nil||running.ID!=job.ID{t.Fatal("file claim",e)}
 if _,e=m.ClaimScheduledTask(ctx);!errors.Is(e,ErrNotFound){t.Fatal("file endpoints not reserved",e)}
 if e=m.FinishFileJob(ctx,job.ID,"rejected","");e!=nil{t.Fatal(e)}
 task,e:=m.ClaimScheduledTask(ctx);if e!=nil{t.Fatal(e)}
 job,e=m.EnqueueFileJob(ctx,"admin",a,b,"/tmp/other","/tmp/dst",false,1);if e!=nil{t.Fatal(e)}
 if _,e=m.ClaimFileJob(ctx);!errors.Is(e,ErrNotFound){t.Fatal("file claim bypassed scheduler lane",e)}
 if e=m.CancelScheduledTask(ctx,"admin",task.ID);e!=nil{t.Fatal(e)}
 if running,e=m.ClaimFileJob(ctx);e!=nil||running.ID!=job.ID{t.Fatal("file lane not released",e)}
}
