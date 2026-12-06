package registry

import (
 "context"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "gorm.io/gorm"
)

// Only unacknowledged unknown tasks are automatically reconciled. Never
// replay a mutation, even if an Agent no longer has the receipt.
func(m *Management) PendingScheduledProofs(ctx context.Context,after string,limit int)([]ScheduledTask,error){
 out:=make([]ScheduledTask,0)
 if limit<1||limit>100||(after!=""&&!validID(after)){return out,ErrInvalidInput}
 q:=m.store.db.WithContext(ctx).Where("state = ? AND acknowledged = ?","unknown",false)
 if after!=""{q=q.Where("id > ?",after)}
 e:=q.Order("id").Limit(limit).Find(&out).Error
 return out,e
}

// ReconcileScheduledProof is called only after a pinned mTLS receipt query.
// A confirmed receipt is bound to the original task ID, action and target.
// Node generation is deliberately rechecked; re-enrollment or certificate
// changes cannot automatically resolve an old execution.
func(m *Management) ReconcileScheduledProof(ctx context.Context,t ScheduledTask,cp string,r fleet.DockerTaskReceipt)error{
 if NativeScheduledResource(t.Action)!=""||!r.Valid()||r.State!="confirmed"||r.ControlPlaneID!=cp||r.NodeID!=t.NodeID||r.Intent.ID!=t.ID||r.Intent.Action.ID!=t.ContainerID||r.Intent.Action.Action!=t.Action{return ErrInvalidInput}
 now:=m.store.now().UTC()
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  if e:=transition(tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",t.NodeID,Approved,t.Generation).UpdateColumn("probe_generation",gorm.Expr("probe_generation")));e!=nil{return e}
  if e:=transition(tx.Model(&ScheduledTask{}).Where("id = ? AND node_id = ? AND container_id = ? AND action = ? AND generation = ? AND state = ? AND acknowledged = ?",t.ID,t.NodeID,t.ContainerID,t.Action,t.Generation,"unknown",false).Updates(map[string]any{"state":"confirmed","code":"AGENT_RECEIPT_CONFIRMED","finished_at":now}));e!=nil{return e}
  if e:=transition(tx.Model(&Operation{}).Where("id = ? AND state = ?",t.ID,"unknown").Updates(map[string]any{"state":"confirmed","finished_at":now}));e!=nil{return e}
  return schedulerAudit(tx,t,"fleet-task-reconcile","receipt_confirmed",now)
 })
}

// RenewScheduledClaim can only extend the current unexpired token. Bound
// leases even if a worker is faulty; dispatch remains non-replayable.
func(m *Management) RenewScheduledClaim(ctx context.Context,t ScheduledTask)error{
 if !validID(t.ID)||!validID(t.LeaseToken)||(t.State!="claimed"&&t.State!="dispatching"){return ErrInvalidInput}
 now:=m.store.now().UTC()
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  // Invalidate heartbeats on disable/re-enrollment or a changed node pin.
  if e:=transition(tx.Model(&ScheduledTask{}).Where("id = ? AND node_id = ? AND generation = ? AND state = ? AND lease_token = ? AND lease_until > ? AND deadline > ?",t.ID,t.NodeID,t.Generation,t.State,t.LeaseToken,now,now).Update("lease_until",now.Add(TaskClaimTTL)));e!=nil{return e}
  return transition(tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",t.NodeID,Approved,t.Generation).UpdateColumn("probe_generation",gorm.Expr("probe_generation")))
 })
}
