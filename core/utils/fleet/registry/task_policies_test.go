package registry
import(
 "context"
 "errors"
 "strings"
 "testing"
 "time"
 "github.com/google/uuid"
)
func TestTaskPolicyRecovery(t *testing.T){
 m,nodes,now:=schedulerFixture(t)
 ctx:=context.Background()
 req:=ScheduledPolicyRequest{RequestID:uuid.NewString(),Action:"restart",IntervalSeconds:300,Targets:[]ScheduledTarget{{NodeID:nodes[0].ID,ContainerID:strings.Repeat("a",64)}}}
 p,e:=m.CreateTaskPolicy(ctx,"admin",req);if e!=nil{t.Fatal(e)}
 retry,e:=m.CreateTaskPolicy(ctx,"admin",req);if e!=nil||retry.ID!=p.ID{t.Fatal("policy idempotency",e)}
 if e=m.MaterializeTaskPolicy(ctx);e!=nil{t.Fatal(e)}
 if e=m.MaterializeTaskPolicy(ctx);!errors.Is(e,ErrNotFound){t.Fatal("duplicate occurrence",e)}
 list,e:=m.TaskPolicies(ctx,"",100);if e!=nil||len(list)!=1||list[0].LastBatchID==""{t.Fatal("cursor not durable",e)}
 first:=list[0].LastBatchID
 *now=now.Add(5*time.Minute)
 if e=m.MaterializeTaskPolicy(ctx);e!=nil{t.Fatal(e)}
 list,e=m.TaskPolicies(ctx,"",100);if e!=nil||list[0].LastBatchID!=first||list[0].LastCode!="PREVIOUS_OCCURRENCE_UNRESOLVED"{t.Fatal("overlapping occurrence",list,e)}
 task,e:=m.ClaimScheduledTask(ctx);if e!=nil{t.Fatal(e)}
 if e=m.CancelScheduledTask(ctx,"admin",task.ID);e!=nil{t.Fatal(e)}
 *now=now.Add(2*time.Hour)
 if e=m.MaterializeTaskPolicy(ctx);e!=nil{t.Fatal(e)}
 list,e=m.TaskPolicies(ctx,"",100);if e!=nil||list[0].LastCode!="MISSED_WINDOW_SKIPPED"||!list[0].NextAt.After(*now){t.Fatal("missed slots replayed",list,e)}
 *now=list[0].NextAt
 if e=m.SetEnabled(ctx,"admin",nodes[0].ID,false);e!=nil{t.Fatal(e)}
 if e=m.SetEnabled(ctx,"admin",nodes[0].ID,true);e!=nil{t.Fatal(e)}
 if e=m.MaterializeTaskPolicy(ctx);e!=nil{t.Fatal(e)}
 list,e=m.TaskPolicies(ctx,"",100);if e!=nil||list[0].State!="stopped"||list[0].LastCode!="NODE_IDENTITY_CHANGED"{t.Fatal("identity change ignored",list,e)}
}

func TestTaskCronUTC(t *testing.T){
 m,nodes,now:=schedulerFixture(t);ctx:=context.Background()
 *now=time.Date(2026,12,6,12,30,0,0,time.UTC)
 req:=ScheduledPolicyRequest{RequestID:uuid.NewString(),Action:"backup.create",Confirm:true,Cron:"0 18 * * *",Targets:[]ScheduledTarget{{NodeID:nodes[0].ID,Body:[]byte("{\"type\":\"app\",\"name\":\"redis\"}")}}}
 p,e:=m.CreateTaskPolicy(ctx,"admin",req);if e!=nil{t.Fatal(e)}
 want:=time.Date(2026,12,6,18,0,0,0,time.UTC)
 if !p.NextAt.Equal(want){t.Fatal("wrong first trigger",p.NextAt)}
 if e=m.MaterializeTaskPolicy(ctx);!errors.Is(e,ErrNotFound){t.Fatal("cron ran early",e)}
 *now=want
 if e=m.MaterializeTaskPolicy(ctx);e!=nil{t.Fatal(e)}
 policies,e:=m.TaskPolicies(ctx,"",100);if e!=nil||len(policies)!=1||!policies[0].NextAt.Equal(want.Add(24*time.Hour)){t.Fatal("wrong next cron",policies,e)}
 for _,spec:=range []string{"@every 1s","CRON_TZ=Asia/Shanghai * * * * *","* * * * *; id","0 0 31 2 *"}{
  if _,e=policyNext(0,spec,*now);!errors.Is(e,ErrInvalidInput){t.Fatal("invalid cron accepted",spec,e)}
 }
 if _,e=policyNext(300,req.Cron,*now);!errors.Is(e,ErrInvalidInput){t.Fatal("mixed recurrence allowed",e)}
}
