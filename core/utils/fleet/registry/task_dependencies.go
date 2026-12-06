package registry

import (
 "context"
 "errors"

 "gorm.io/gorm"
)

type ScheduledDependency struct{
 TaskID string `gorm:"primaryKey;size:36"`
 PredecessorID string `gorm:"primaryKey;size:36"`
}
func(ScheduledDependency)TableName()string{return "fleet_task_dependencies"}

// Indices refer to the original request order. Check the entire graph before
// persisting anything. Explicit edges and implicit sequential mode are exclusive.
func validScheduledGraph(targets []ScheduledTarget,sequential bool)bool{
 color:=make([]uint8,len(targets))
 for i,t:=range targets{
  if sequential&&len(t.After)>0||len(t.After)>len(targets){return false}
  seen:=map[int]bool{}
  for _,p:=range t.After{if p<0||p>=len(targets)||p==i||seen[p]{return false};seen[p]=true}
 }
 var visit func(int)bool
 visit=func(i int)bool{
  if color[i]==1{return false};if color[i]==2{return true}
  color[i]=1
  for _,p:=range targets[i].After{if !visit(p){return false}}
  color[i]=2;return true
 }
 for i:=range targets{if !visit(i){return false}}
 return true
}
const blockedDependencySQL="(EXISTS (SELECT 1 FROM fleet_scheduled_tasks p WHERE p.id = fleet_scheduled_tasks.depends_on AND p.batch_id = fleet_scheduled_tasks.batch_id AND p.state IN ('rejected','cancelled')) OR EXISTS (SELECT 1 FROM fleet_task_dependencies e JOIN fleet_scheduled_tasks p ON p.id = e.predecessor_id WHERE e.task_id = fleet_scheduled_tasks.id AND p.batch_id = fleet_scheduled_tasks.batch_id AND p.state IN ('rejected','cancelled')))"
func(m *Management) rejectBlockedScheduledTasks(ctx context.Context)error{
 // Unknown is deliberately not a terminal dependency failure: a later
 // receipt may prove success. Reject descendants only of proven failure.
 var rows []ScheduledTask
 if e:=m.store.db.WithContext(ctx).Where("state = ? AND "+blockedDependencySQL,"queued").Limit(100).Find(&rows).Error;e!=nil{return e}
 for _,t:=range rows{
  e:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
   if e:=transition(tx.Model(&ScheduledTask{}).Where("id = ? AND state = ? AND "+blockedDependencySQL,t.ID,"queued").UpdateColumn("state",gorm.Expr("state")));e!=nil{return e}
   return settleScheduled(tx,t,t.Actor,"rejected","DEPENDENCY_FAILED",m.store.now().UTC(),false)
  })
  if e!=nil&&!errors.Is(e,ErrStateConflict){return e}
 }
 return nil
}
