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
