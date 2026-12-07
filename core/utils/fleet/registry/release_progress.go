package registry

import(
 "context"

 "gorm.io/gorm"
)

// Only the live dispatch token may publish progress. The offset is the
// receiver's current durable acknowledgement, not bytes sent by Core.
// A retry can legitimately report a smaller offset if partial state was lost.
func(m *Management) RecordReleaseProgress(ctx context.Context,t ScheduledTask,phase string,total,ack int64)error{
 if !validID(t.ID)||!validID(t.LeaseToken)||total<0||ack<0||ack>total||total>512<<20{return ErrInvalidInput}
 switch t.Action{
 case "release.distribute":
  if total==0||(phase!="transferring"&&phase!="verified"){return ErrInvalidInput}
  if phase=="verified"&&ack!=total{return ErrInvalidInput}
 case "release.install":
  if total!=0||ack!=0{return ErrInvalidInput}
  switch phase{case "queued","preparing","stopping","snapshotting","applying","starting","verifying","rolling_back","confirmed","rolled_back","rejected","unknown":default:return ErrInvalidInput}
 default:return ErrInvalidInput
 }
 now:=m.store.now().UTC()
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  if e:=transition(tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",t.NodeID,Approved,t.Generation).UpdateColumn("probe_generation",gorm.Expr("probe_generation")));e!=nil{return e}
  query:=func()*gorm.DB{return tx.Model(&ScheduledTask{}).Where("id = ? AND node_id = ? AND action = ? AND generation = ? AND state = ? AND lease_token = ? AND lease_until > ?",t.ID,t.NodeID,t.Action,t.Generation,"dispatching",t.LeaseToken,now)}
  var previous ScheduledTask
  if e:=query().Take(&previous).Error;e!=nil{if e==gorm.ErrRecordNotFound{return ErrStateConflict};return e}
  if e:=transition(query().Updates(map[string]any{"phase":phase,"total_bytes":total,"acknowledged_bytes":ack}));e!=nil{return e}
  // Only persist observed phase changes, not every chunk or repeated poll.
  // Audit and checkpoint are committed in the same SQLite transaction.
  if previous.Phase!=phase{
   return tx.Create(&AuditEvent{Actor:t.Actor,Action:"release.phase",TargetID:t.NodeID,ResourceType:"release",ResourceID:t.ID,OperationID:t.ID,Outcome:phase,CreatedAt:now}).Error
  }
  return nil
 })
}


// Use the existing persistent audit journal, with a bounded query scoped
// to a real release task. No command output or arbitrary remote text.
func(m *Management) ReleaseTaskEvents(ctx context.Context,id string,before uint64,limit int)([]AuditEvent,error){
 if !validID(id)||limit<1||limit>100{return nil,ErrInvalidInput}
 var t ScheduledTask
 db:=m.store.db.WithContext(ctx)
 if e:=db.Where("id = ? AND action IN ?",id,[]string{"release.distribute","release.install"}).Take(&t).Error;e!=nil{
  if e==gorm.ErrRecordNotFound{return nil,ErrNotFound};return nil,e
 }
 rows:=make([]AuditEvent,0)
 q:=db.Where("operation_id = ? AND target_id = ? AND resource_type = ?",id,t.NodeID,"release")
 if before!=0{q=q.Where("id < ?",before)}
 e:=q.Order("id DESC").Limit(limit).Find(&rows).Error
 return rows,e
}


// Persistent failure/uncertainty inbox derived directly from task state.
// No transient delivery dependency; acknowledgment does not erase history.
func(m *Management) ReleaseAlerts(ctx context.Context,limit int)([]ScheduledTask,error){
 if limit<1||limit>100{return nil,ErrInvalidInput}
 rows:=make([]ScheduledTask,0)
 e:=m.store.db.WithContext(ctx).Where("action IN ? AND (state = ? OR (state = ? AND acknowledged = ?))",[]string{"release.install","release.distribute"},"rejected","unknown",false).Order("finished_at DESC, id DESC").Limit(limit).Find(&rows).Error
 return rows,e
}
