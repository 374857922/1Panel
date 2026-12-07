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
  return transition(tx.Model(&ScheduledTask{}).Where("id = ? AND node_id = ? AND action = ? AND generation = ? AND state = ? AND lease_token = ? AND lease_until > ?",t.ID,t.NodeID,t.Action,t.Generation,"dispatching",t.LeaseToken,now).Updates(map[string]any{"phase":phase,"total_bytes":total,"acknowledged_bytes":ack}))
 })
}
