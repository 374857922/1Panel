package registry
import (
	"context"
	"errors"
	"testing"
	"time"
	"strings"
)
func TestFileJobQueueLifecycle(t *testing.T){
	s,db,csr:=setup(t)
	for _,migrate:=range []func()error{func()error{return MigrateManagement(db)},func()error{return MigrateOperations(db)},func()error{return MigrateFileJobs(db)}}{if err:=migrate();err!=nil{t.Fatal(err)}}
	m:=&Management{store:s};ctx:=context.Background()
	makeNode:=func(name,endpoint string)Node{
		i:=issue(t,s,name,endpoint);n,e:=s.Consume(ctx,i.Token,csr);if e!=nil{t.Fatal(e)}
		if e=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);e!=nil{t.Fatal(e)}
		n,e=m.Get(ctx,n.ID);if e!=nil{t.Fatal(e)};return n
	}
	src,dst:=makeNode("source","https://10.0.0.2:9443"),makeNode("dest","https://10.0.0.3:9443")
	j,e:=m.EnqueueFileJob(ctx,"admin",src,dst,"/data/a","/backup",false,10);if e!=nil{t.Fatal(e)}
	if _,e=m.EnqueueFileJob(ctx,"admin",src,dst,"/other/a","/backup",false,10);!errors.Is(e,ErrStateConflict){t.Fatalf("overlapping queue %v",e)}
	p,e:=m.SearchOperations(ctx,OperationSearch{State:"queued",Limit:10});if e!=nil||len(p.Items)!=2{t.Fatalf("paired queue %+v %v",p,e)}
	claimed,e:=m.ClaimFileJob(ctx);if e!=nil||claimed.ID!=j.ID{t.Fatalf("claim %+v %v",claimed,e)}
	if _,e=m.ClaimFileJob(ctx);!errors.Is(e,ErrNotFound){t.Fatalf("duplicate claim %v",e)}
	if e=m.CancelFileJob(ctx,j.ID);!errors.Is(e,ErrStateConflict){t.Fatalf("cancel running %v",e)}
	if e=m.FinishFileJob(ctx,j.ID,"confirmed",strings.Repeat("a",64));!errors.Is(e,ErrStateConflict){t.Fatalf("confirmed without bytes %v",e)}
	if e=m.RecordFileProgress(ctx,j.SourceOperationID,j.DestinationOperationID,10,10);e!=nil{t.Fatal(e)}
	if e=m.FinishFileJob(ctx,j.ID,"confirmed",strings.Repeat("a",64));e!=nil{t.Fatal(e)}
	j,e=m.EnqueueFileJob(ctx,"admin",src,dst,"/data/b","/backup",false,10);if e!=nil{t.Fatal(e)}
	if e=m.CancelFileJob(ctx,j.ID);e!=nil{t.Fatal(e)}
	j,e=m.EnqueueFileJob(ctx,"admin",src,dst,"/data/c","/backup",false,10);if e!=nil{t.Fatal(e)}
	if _,e=m.ClaimFileJob(ctx);e!=nil{t.Fatal(e)}
	now:=s.now().Add(40*time.Minute);s.now=func()time.Time{return now}
	if e=m.ExpireFileJobs(ctx);e!=nil{t.Fatal(e)}
	got,e:=m.FileJob(ctx,j.ID);if e!=nil||got.State!="unknown"{t.Fatalf("expired running %+v %v",got,e)}
	if _,e=m.ClaimFileJob(ctx);!errors.Is(e,ErrNotFound){t.Fatalf("replayed unknown %v",e)}
	if e=m.ResumeFileJob(ctx,"admin",j.ID);!errors.Is(e,ErrStateConflict){t.Fatalf("resumed without source hash %v",e)}
	j,e=m.EnqueueFileJob(ctx,"admin",src,dst,"/data/d","/backup",false,10);if e!=nil{t.Fatal(e)}
	if _,e=m.ClaimFileJob(ctx);e!=nil{t.Fatal(e)}
	hash:=strings.Repeat("b",64)
	if e=m.RecordFileSourceDigest(ctx,j.ID,hash);e!=nil{t.Fatal(e)}
	if e=m.RecordFileSourceDigest(ctx,j.ID,strings.Repeat("c",64));!errors.Is(e,ErrStateConflict){t.Fatalf("source hash changed %v",e)}
	if e=m.RecordFileProgress(ctx,j.SourceOperationID,j.DestinationOperationID,10,5);e!=nil{t.Fatal(e)}
	if e=m.FinishFileJob(ctx,j.ID,"unknown","");e!=nil{t.Fatal(e)}
	if e=m.ResumeFileJob(ctx,"admin",j.ID);e!=nil{t.Fatal(e)}
	retry,e:=m.ClaimFileJob(ctx);if e!=nil||retry.ID!=j.ID||retry.SourceSHA256!=hash{t.Fatalf("resume %+v %v",retry,e)}
	op,e:=m.Operation(ctx,src.ID,j.SourceOperationID);if e!=nil||op.AcknowledgedBytes==nil||*op.AcknowledgedBytes!=0{t.Fatalf("resume progress %+v %v",op,e)}
}
