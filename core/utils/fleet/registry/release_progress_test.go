package registry
import(
 "context"
 "errors"
 "strings"
 "testing"
 "github.com/google/uuid"
)
func TestReleaseTransferProgressAndRetry(t *testing.T){
 m,nodes,_:=schedulerFixture(t);ctx:=context.Background()
 body:=[]byte("{\"digest\":\""+strings.Repeat("a",64)+"\"}")
 req:=ScheduledBatchRequest{RequestID:uuid.NewString(),Action:"release.distribute",Confirm:true,Targets:[]ScheduledTarget{{NodeID:nodes[0].ID,Body:body}}}
 if _,e:=m.EnqueueScheduledBatch(ctx,"admin",req);e!=nil{t.Fatal(e)}
 task,e:=m.ClaimScheduledTask(ctx);if e!=nil{t.Fatal(e)}
 if e=m.DispatchScheduledTask(ctx,task);e!=nil{t.Fatal(e)}
 task.State="dispatching"
 if e=m.RecordReleaseProgress(ctx,task,"transferring",300,100);e!=nil{t.Fatal(e)}
 if e=m.RecordReleaseProgress(ctx,task,"transferring",300,100);e!=nil{t.Fatal(e)}
 bad:=task;bad.LeaseToken=uuid.NewString()
 if e=m.RecordReleaseProgress(ctx,bad,"transferring",300,200);!errors.Is(e,ErrStateConflict){t.Fatal("stale progress accepted",e)}
 if e=m.FinishScheduledTask(ctx,task,"queued","RELEASE_TRANSFER_RETRY");e!=nil{t.Fatal(e)}
 rows,e:=m.ScheduledTasks(ctx,req.RequestID,"","",100)
 if e!=nil||len(rows)!=1||rows[0].State!="queued"||rows[0].AcknowledgedBytes!=100{t.Fatal("checkpoint lost",rows,e)}
 events,e:=m.ReleaseTaskEvents(ctx,task.ID,0,100);if e!=nil{t.Fatal(e)}
 phases:=0;for _,ev:=range events{if ev.Action=="release.phase"{phases++;if ev.Outcome!="transferring"{t.Fatal(ev)}}}
 if phases!=1{t.Fatal("missing or duplicated phase",events)}
 op,e:=m.Operation(ctx,task.NodeID,task.ID);if e!=nil||op.State!="queued"{t.Fatal("operation not reset",op,e)}
 if e=m.RecordReleaseProgress(ctx,task,"transferring",300,200);!errors.Is(e,ErrStateConflict){t.Fatal("old worker published",e)}
}
