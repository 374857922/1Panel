package registry

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)
func TestOperationIntentAndLifecycle(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	if err:=MigrateOperations(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s};ctx:=context.Background()
	i:=issue(t,s,"edge","https://10.0.0.2:9443")
	n,err:=s.Consume(ctx,i.Token,csr);if err!=nil{t.Fatal(err)}
	a:=fleet.ContainerAction{ID:strings.Repeat("a",64),Action:"stop"}
	if _,err=m.BeginOperation(ctx,"admin",n,a);!errors.Is(err,ErrStateConflict){t.Fatalf("pending: %v",err)}
	if err=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	n,err=m.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	op,err:=m.BeginOperation(ctx,"admin",n,a);if err!=nil{t.Fatal(err)}
	if err=m.FinishOperation(ctx,op.ID,"unknown");err!=nil{t.Fatal(err)}
	if err=m.FinishOperation(ctx,op.ID,"confirmed");!errors.Is(err,ErrStateConflict){t.Fatalf("changed result: %v",err)}
	if err=m.SetEnabled(ctx,"admin",n.ID,false);err!=nil{t.Fatal(err)}
	if _,err=m.BeginOperation(ctx,"admin",n,a);!errors.Is(err,ErrStateConflict){t.Fatalf("disabled: %v",err)}
	if err=m.SetEnabled(ctx,"admin",n.ID,true);err!=nil{t.Fatal(err)}
	if _,err=m.BeginOperation(ctx,"admin",n,a);!errors.Is(err,ErrStateConflict){t.Fatalf("old generation: %v",err)}
	items,err:=m.Operations(ctx,n.ID,10)
	if err!=nil||len(items)!=1||items[0].State!="unknown"||items[0].ContainerID!=a.ID{t.Fatalf("audit: %v %v",items,err)}
}

func TestNativeSubmittedOperationLifecycle(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	if err:=MigrateOperations(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s};ctx:=context.Background()
	i:=issue(t,s,"native","https://10.0.0.5:9443")
	n,err:=s.Consume(ctx,i.Token,csr);if err!=nil{t.Fatal(err)}
	if err=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	n,err=m.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	taskID:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	op,err:=m.BeginNativeOperation(ctx,"admin",n,"compose","deploy",taskID);if err!=nil{t.Fatal(err)}
	if err=m.FinishOperation(ctx,op.ID,"submitted");err!=nil{t.Fatal(err)}
	op,err=m.Operation(ctx,n.ID,op.ID)
	if err!=nil||op.State!="submitted"||op.FinishedAt!=nil||op.ResourceID!=taskID{t.Fatalf("submitted %+v %v",op,err)}
	if err=m.FinishOperation(ctx,op.ID,"confirmed");err!=nil{t.Fatal(err)}
	op,err=m.Operation(ctx,n.ID,op.ID)
	if err!=nil||op.State!="confirmed"||op.FinishedAt==nil{t.Fatalf("confirmed %+v %v",op,err)}
	if err=m.FinishOperation(ctx,op.ID,"rejected");!errors.Is(err,ErrStateConflict){t.Fatalf("rewrote terminal result %v",err)}
}

func TestOperationCenterPaginationAndVerifiedResolution(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	if err:=MigrateOperations(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s};ctx:=context.Background()
	i:=issue(t,s,"operation-center","https://10.0.0.9:9443")
	n,err:=s.Consume(ctx,i.Token,csr);if err!=nil{t.Fatal(err)}
	if err=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	n,err=m.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	taskID:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	op,err:=m.BeginNativeOperation(ctx,"admin",n,"compose","deploy",taskID);if err!=nil{t.Fatal(err)}
	if err=m.FinishOperation(ctx,op.ID,"unknown");err!=nil{t.Fatal(err)}
	for k:=0;k<4;k++{
		if _,err=m.BeginNativeOperation(ctx,"admin",n,"app","install",taskID);err!=nil{t.Fatal(err)}
	}
	page,err:=m.SearchOperations(ctx,OperationSearch{Limit:2})
	if err!=nil||len(page.Items)!=2||page.NextBefore==""||page.Items[0].NodeName!=n.Name{t.Fatalf("first page %+v %v",page,err)}
	seen:=map[string]bool{}
	for {
		for _,row:=range page.Items{if seen[row.ID]{t.Fatal("duplicate operation")};seen[row.ID]=true}
		if page.NextBefore==""{break}
		page,err=m.SearchOperations(ctx,OperationSearch{Limit:2,Before:page.NextBefore});if err!=nil{t.Fatal(err)}
	}
	if len(seen)!=5{t.Fatalf("missing records %v",seen)}
	page,err=m.SearchOperations(ctx,OperationSearch{Limit:10,NodeID:n.ID,State:"unknown",ResourceType:"compose"})
	if err!=nil||len(page.Items)!=1||page.Items[0].ID!=op.ID{t.Fatalf("filtered page %+v %v",page,err)}
	if err=m.ReconcileNativeOperation(ctx,op.ID,"confirmed");err!=nil{t.Fatal(err)}
	updated,err:=m.Operation(ctx,n.ID,op.ID)
	if err!=nil||updated.State!="confirmed"||updated.FinishedAt==nil{t.Fatalf("verified result %+v %v",updated,err)}
	if err=m.ReconcileNativeOperation(ctx,op.ID,"rejected");!errors.Is(err,ErrStateConflict){t.Fatalf("terminal rewrite %v",err)}
	if err=m.Revoke(ctx,"admin",n.ID);err!=nil{t.Fatal(err)}
	// Existing historical operations must not depend on live node status.
	page,err=m.SearchOperations(ctx,OperationSearch{Limit:10,NodeID:n.ID})
	if err!=nil||len(page.Items)!=5{t.Fatalf("historical records %+v %v",page,err)}
	if _,err=m.SearchOperations(ctx,OperationSearch{Limit:10,State:"invalid"});!errors.Is(err,ErrInvalidInput){t.Fatalf("invalid state %v",err)}
}

func TestFileProgressAndPendingNativeScan(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	if err:=MigrateOperations(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s};ctx:=context.Background()
	i:=issue(t,s,"progress","https://10.0.0.12:9443")
	n,err:=s.Consume(ctx,i.Token,csr);if err!=nil{t.Fatal(err)}
	if err=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	n,err=m.Get(ctx,n.ID);if err!=nil{t.Fatal(err)}
	out,err:=m.BeginNativeOperation(ctx,"admin",n,"file","copy-out","");if err!=nil{t.Fatal(err)}
	in,err:=m.BeginNativeOperation(ctx,"admin",n,"file","copy-in","");if err!=nil{t.Fatal(err)}
	if err=m.RecordFileProgress(ctx,out.ID,in.ID,100,40);err!=nil{t.Fatal(err)}
	if err=m.RecordFileProgress(ctx,out.ID,in.ID,100,30);!errors.Is(err,ErrStateConflict){t.Fatalf("regression %v",err)}
	if err=m.FinishOperation(ctx,in.ID,"unknown");err!=nil{t.Fatal(err)}
	if err=m.RecordFileProgress(ctx,out.ID,in.ID,100,60);!errors.Is(err,ErrStateConflict){t.Fatalf("terminal write %v",err)}
	got,err:=m.Operation(ctx,n.ID,out.ID)
	if err!=nil||got.AcknowledgedBytes==nil||*got.AcknowledgedBytes!=40{t.Fatalf("paired update not rolled back %+v %v",got,err)}
	task,err:=m.BeginNativeOperation(ctx,"admin",n,"backup","create","a1b2c3d4-e5f6-4789-8abc-0123456789ab");if err!=nil{t.Fatal(err)}
	items,err:=m.PendingNativeOperations(ctx,"",10)
	if err!=nil||len(items)!=1||items[0].ID!=task.ID{t.Fatalf("pending scan %+v %v",items,err)}
	if err=m.ReconcileNativeOperation(ctx,task.ID,"confirmed");err!=nil{t.Fatal(err)}
	items,err=m.PendingNativeOperations(ctx,"",10)
	if err!=nil||len(items)!=0{t.Fatalf("terminal scan %+v %v",items,err)}
}
