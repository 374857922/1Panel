package adminapi

import (
	"context"
	"errors"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/google/uuid"
)

// RunNativeReconciler resumes outcome queries after a Core restart. The
// persisted operation is the source of truth; this worker never submits work.
// A bounded page per tick and cursor rotation avoid starvation by offline nodes.
func(a API) RunNativeReconciler(ctx context.Context,report func(error)){
	if a.Store==nil{return}
	after:=""
	for ctx.Err()==nil{
		items,err:=a.Store.PendingNativeOperations(ctx,after,16)
		if err!=nil{
			if ctx.Err()==nil&&report!=nil{report(err)}
		}else{
			for _,op:=range items{
				if ctx.Err()!=nil{return}
				if err:=a.reconcilePersisted(ctx,op);err!=nil&&!errors.Is(err,registry.ErrStateConflict)&&ctx.Err()==nil&&report!=nil{report(err)}
				after=op.ID
			}
			if len(items)<16{after=""}
		}
		timer:=time.NewTimer(15*time.Second)
		select{case <-ctx.Done():timer.Stop();return;case <-timer.C:}
	}
}

func(a API) reconcilePersisted(parent context.Context,op registry.Operation)error{
	id,err:=uuid.Parse(op.ResourceID)
	if err!=nil||id==uuid.Nil||id.String()!=op.ResourceID{return nil}
	ctx,cancel:=context.WithTimeout(parent,8*time.Second)
	defer cancel()
	n,_,err:=a.eligibleNode(ctx,op.NodeID,"panel-proxy")
	if err!=nil{return nil}
	client,endpoint,err:=a.clientForNode(ctx,n)
	if err!=nil{return nil}
	defer client.CloseIdleConnections()
	watch,stop:=client.watch(ctx)
	defer stop()
	state,err:=nativeTaskState(watch,client.Client,endpoint,op.Actor,op.ResourceID)
	if err!=nil{return nil}
	if watch.Err()!=nil{return watch.Err()}
	switch state{
	case "Success":return a.Store.ReconcileNativeOperation(watch,op.ID,"confirmed")
	case "Failed":return a.Store.ReconcileNativeOperation(watch,op.ID,"rejected")
	default:return nil
	}
}
