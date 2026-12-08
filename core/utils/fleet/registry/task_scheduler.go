package registry

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/google/uuid"
 "gorm.io/gorm"
 "gorm.io/gorm/clause"
)

const TaskSchedulerConcurrency=4
const TaskClaimTTL=90*time.Second
const taskQueueLimit=512
const taskMaxAttempts=5

type ScheduledTarget struct{
 NodeID string `json:"nodeId"`
 ContainerID string `json:"containerId,omitempty"`
 Body json.RawMessage `json:"body,omitempty"`
 After []int `json:"after,omitempty"`
}
type ScheduledBatchRequest struct{
 RequestID string `json:"requestId"`
 Action string `json:"action"`
 Confirm bool `json:"confirm,omitempty"`
 Sequential bool `json:"sequential,omitempty"`
 DistributeFirst bool `json:"distributeFirst,omitempty"`
 Priority int `json:"priority,omitempty"`
 Targets []ScheduledTarget `json:"targets"`
 RunAt *time.Time `json:"runAt,omitempty"`
}
type ScheduledBatch struct{
 ID string `gorm:"primaryKey;size:36" json:"id"`
 Actor string `json:"actor"`
 Digest string `json:"-"`
 CreatedAt time.Time `json:"createdAt"`
}
func(ScheduledBatch)TableName()string{return "fleet_task_batches"}
type ScheduledTask struct{
 ID string `gorm:"primaryKey;size:36" json:"id"`
 BatchID string `gorm:"index;size:36" json:"batchId"`
 DependsOn string `gorm:"size:36;not null;default:''" json:"dependsOn,omitempty"`
 Priority int `gorm:"not null;default:0" json:"priority"`
 NodeID string `gorm:"index;size:36" json:"nodeId"`
 ContainerID string `json:"containerId,omitempty"`
 Body []byte `json:"-"`
 Actor string `json:"actor"`
 Action string `json:"action"`
 Generation uint64 `json:"-"`
 State string `gorm:"index:idx_fleet_tasks_ready,priority:1" json:"state"`
 Attempts int `json:"attempts"`
 RunAt time.Time `gorm:"index:idx_fleet_tasks_ready,priority:2" json:"runAt"`
 Deadline time.Time `json:"deadline"`
 LeaseUntil *time.Time `json:"leaseUntil,omitempty"`
 LeaseToken string `gorm:"index;size:36" json:"-"`
 Code string `json:"code,omitempty"`
 Phase string `json:"phase,omitempty"`
 TotalBytes int64 `json:"totalBytes,omitempty"`
 AcknowledgedBytes int64 `json:"acknowledgedBytes,omitempty"`
 Acknowledged bool `json:"acknowledged"`
 CreatedAt time.Time `json:"createdAt"`
 FinishedAt *time.Time `json:"finishedAt,omitempty"`
}
func(ScheduledTask)TableName()string{return "fleet_scheduled_tasks"}
func MigrateTaskScheduler(db *gorm.DB)error{return db.AutoMigrate(&ScheduledBatch{},&ScheduledTask{},&ScheduledDependency{})}

func schedulerAudit(tx *gorm.DB,t ScheduledTask,actor,state string,now time.Time)error{
 resource,id,_:=scheduledResource(t)
 return tx.Create(&AuditEvent{Actor:actor,Action:"scheduler."+state,TargetID:t.NodeID,ResourceType:resource,ResourceID:id,OperationID:t.ID,Outcome:state,CreatedAt:now}).Error
}

func createScheduledTask(tx *gorm.DB, task ScheduledTask) error {
	if err := tx.Create(&task).Error; err != nil {
		return err
	}
	resource, id, action := scheduledResource(task)
	op := Operation{ID: task.ID, NodeID: task.NodeID, ContainerID: task.ContainerID, ResourceType: resource, ResourceID: id, Actor: task.Actor, Action: action, State: "queued", CreatedAt: task.CreatedAt}
	if err := tx.Create(&op).Error; err != nil {
		return err
	}
	return schedulerAudit(tx, task, task.Actor, "queued", task.CreatedAt)
}

// All targets and their operation/audit records commit together. Retrying the
// same request ID with the same actor and content returns the original batch.
func(m *Management) EnqueueScheduledBatch(ctx context.Context,actor string,req ScheduledBatchRequest)([]ScheduledTask,error){
 if !validActor(actor)||!validID(req.RequestID)||len(req.Targets)==0||len(req.Targets)>MaxBatchNodes{return nil,ErrInvalidInput}
 if req.Action=="release.install"&&(!req.Sequential||len(req.Targets)>4||req.RunAt!=nil){return nil,ErrInvalidInput}
 if req.DistributeFirst && req.Action != "release.install" { return nil, ErrInvalidInput }
 if req.Priority < -5 || req.Priority > 5 || !validScheduledGraph(req.Targets,req.Sequential){return nil,ErrInvalidInput}
 seen:=map[string]bool{}
 native:=NativeScheduledResource(req.Action)!=""
 if native&&!req.Confirm{return nil,ErrInvalidInput}
 for i,t:=range req.Targets{
  key:=t.NodeID+":"+t.ContainerID
  if !validID(t.NodeID)||seen[key]{return nil,ErrInvalidInput}
  if native{
   if t.ContainerID!=""{return nil,ErrInvalidInput}
   canonical,e:=CanonicalNativeTaskReference(req.Action,t.Body);if e!=nil{return nil,e}
   req.Targets[i].Body=canonical
  }else if len(t.Body)!=0||!(fleet.ContainerAction{ID:t.ContainerID,Action:req.Action}).Valid(){return nil,ErrInvalidInput}
  seen[key]=true
 }
 if req.RunAt!=nil{v:=req.RunAt.UTC();req.RunAt=&v}
 data,err:=json.Marshal(req);if err!=nil{return nil,err}
 sum:=sha256.Sum256(data);digest:=hex.EncodeToString(sum[:])
 now:=m.store.now().UTC()
 countTargets, deadline := len(req.Targets), time.Hour
 if req.DistributeFirst {
  countTargets *= 2
  deadline *= time.Duration(len(req.Targets))
 }
 tasks:=make([]ScheduledTask,0,countTargets)
 err=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  batch:=ScheduledBatch{ID:req.RequestID,Actor:actor,Digest:digest,CreatedAt:now}
  created:=tx.Clauses(clause.OnConflict{DoNothing:true}).Create(&batch)
  if created.Error!=nil{return created.Error}
  if created.RowsAffected==0{
   var prior ScheduledBatch
   if e:=tx.Where("id = ?",req.RequestID).Take(&prior).Error;e!=nil{return e}
   if prior.Actor!=actor||prior.Digest!=digest{return ErrStateConflict}
   return tx.Where("batch_id = ?",req.RequestID).Order("id").Find(&tasks).Error
  }
  run:=now
  if req.RunAt!=nil{
   run=*req.RunAt
   if run.Before(now.Add(-time.Minute))||run.After(now.Add(30*24*time.Hour)){return ErrInvalidInput}
   if run.Before(now){run=now}
  }
  var count int64
  if e:=tx.Model(&ScheduledTask{}).Where("state IN ?",[]string{"queued","claimed","dispatching"}).Count(&count).Error;e!=nil{return e}
  if count+int64(countTargets)>taskQueueLimit{return ErrStateConflict}
  predecessor:=""
  for _,target:=range req.Targets{
   var n Node
   if e:=tx.Where("id = ? AND state = ?",target.NodeID,Approved).Take(&n).Error;e!=nil{return ErrStateConflict}
   t:=ScheduledTask{ID:uuid.NewString(),BatchID:batch.ID,NodeID:n.ID,ContainerID:target.ContainerID,Body:target.Body,Actor:actor,Action:req.Action,Generation:n.ProbeGeneration,Priority:req.Priority,State:"queued",RunAt:run,Deadline:run.Add(deadline),CreatedAt:now}
   if req.DistributeFirst {
    transfer := t
    transfer.ID = uuid.NewString()
    transfer.Action = "release.distribute"
    transfer.DependsOn = predecessor
    if err := createScheduledTask(tx, transfer); err != nil { return err }
    tasks = append(tasks, transfer)
    predecessor = transfer.ID
   }
   if req.Sequential{t.DependsOn=predecessor;predecessor=t.ID}
   if err := createScheduledTask(tx, t); err != nil { return err }
   tasks=append(tasks,t)
  }
  for i,target:=range req.Targets{
   for _,index:=range target.After{if e:=tx.Create(&ScheduledDependency{TaskID:tasks[i].ID,PredecessorID:tasks[index].ID}).Error;e!=nil{return e}}
  }
  return nil
 })
 if err!=nil{return nil,err};return tasks,nil
}

// Claim is a single SQLite write statement. The subquery enforces a shared
// global worker cap and one scheduler mutation per node, across workers.
// Unknown dispatched outcomes quarantine that node's scheduler lane until
// explicitly acknowledged after an operator checks the remote state.
func(m *Management) ClaimScheduledTask(ctx context.Context)(ScheduledTask,error){
 now:=m.store.now().UTC();token:=uuid.NewString();until:=now.Add(TaskClaimTTL)
 var t ScheduledTask
 err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  fileGuard:=""
  if tx.Migrator().HasTable(&FileJob{}){fileGuard=" AND NOT EXISTS (SELECT 1 FROM fleet_file_jobs f WHERE f.state = 'running' AND (f.source_node_id = q.node_id OR f.destination_node_id = q.node_id))"}
  r:=tx.Exec("UPDATE fleet_scheduled_tasks SET state = ?, lease_token = ?, lease_until = ?, attempts = attempts + 1 WHERE id = (SELECT q.id FROM fleet_scheduled_tasks q WHERE q.state = ? AND q.run_at <= ? AND q.deadline > ? AND q.attempts < ? AND (q.depends_on = '' OR EXISTS (SELECT 1 FROM fleet_scheduled_tasks d WHERE d.id = q.depends_on AND d.batch_id = q.batch_id AND d.state = 'confirmed')) AND NOT EXISTS (SELECT 1 FROM fleet_task_dependencies e LEFT JOIN fleet_scheduled_tasks p ON p.id = e.predecessor_id AND p.batch_id = q.batch_id WHERE e.task_id = q.id AND (p.id IS NULL OR p.state <> 'confirmed')) AND NOT EXISTS (SELECT 1 FROM fleet_scheduled_tasks a WHERE a.node_id = q.node_id AND (a.state IN ('claimed','dispatching') OR (a.state = 'unknown' AND a.acknowledged = ?))) AND (q.action <> 'release.install' OR NOT EXISTS (SELECT 1 FROM fleet_scheduled_tasks u WHERE u.action = 'release.install' AND (u.state IN ('claimed','dispatching') OR (u.state = 'unknown' AND u.acknowledged = 0)))) AND (SELECT COUNT(*) FROM fleet_scheduled_tasks WHERE state IN ('claimed','dispatching')) < ?"+fileGuard+" ORDER BY q.priority DESC, q.run_at, q.created_at, q.id LIMIT 1) AND state = ?","claimed",token,until,"queued",now,now,taskMaxAttempts,false,TaskSchedulerConcurrency,"queued")
  if r.Error!=nil{return r.Error}
  if r.RowsAffected!=1{return ErrNotFound}
  return tx.Where("lease_token = ? AND state = ?",token,"claimed").Take(&t).Error
 })
 return t,err
}

// Dispatch is a durable fence: an expired or replaced preflight worker
// cannot begin a mutation. Once this transaction commits, no automatic replay.
func(m *Management) DispatchScheduledTask(ctx context.Context,t ScheduledTask)error{
 now:=m.store.now().UTC()
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  if e:=transition(tx.Model(&ScheduledTask{}).Where("id = ? AND lease_token = ? AND state = ? AND lease_until > ? AND deadline > ?",t.ID,t.LeaseToken,"claimed",now,now).Update("state","dispatching"));e!=nil{return e}
  if e:=transition(tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",t.NodeID,Approved,t.Generation).UpdateColumn("probe_generation",gorm.Expr("probe_generation")));e!=nil{return e}
  if e:=transition(tx.Model(&Operation{}).Where("id = ? AND state = ?",t.ID,"queued").Update("state","started"));e!=nil{return e}
  return schedulerAudit(tx,t,t.Actor,"dispatching",now)
 })
}

func settleScheduled(tx *gorm.DB,t ScheduledTask,actor,state,code string,now time.Time,expired bool)error{
 q:=tx.Model(&ScheduledTask{}).Where("id = ? AND state = ? AND lease_token = ?",t.ID,t.State,t.LeaseToken)
 if expired{if t.State=="queued"{q=q.Where("deadline <= ?",now)}else{q=q.Where("lease_until <= ?",now)}}
 fields:=map[string]any{"state":state,"code":code,"lease_token":"","lease_until":nil}
 if state=="queued"{
  delay:=time.Duration(1<<min(t.Attempts,5))*5*time.Second
  fields["run_at"]=now.Add(delay)
 }else{fields["finished_at"]=now}
 if e:=transition(q.Updates(fields));e!=nil{return e}
 if state=="queued"&&t.State=="dispatching"{
  if t.Action!="release.distribute"{return ErrInvalidInput}
  if e:=transition(tx.Model(&Operation{}).Where("id = ? AND state = ?",t.ID,"started").Updates(map[string]any{"state":"queued","finished_at":nil}));e!=nil{return e}
 }
 if state!="queued"{
  from:="queued";if t.State=="dispatching"{from="started"}
  to:=state;if state=="cancelled"{to="rejected"}
  if e:=transition(tx.Model(&Operation{}).Where("id = ? AND state = ?",t.ID,from).Updates(map[string]any{"state":to,"finished_at":now}));e!=nil{return e}
 }
 return schedulerAudit(tx,t,actor,state,now)
}

func(m *Management) FinishScheduledTask(ctx context.Context,t ScheduledTask,state,code string)error{
 now:=m.store.now().UTC()
 if t.State=="claimed"{
  if state!="queued"&&state!="rejected"{return ErrInvalidInput}
  if state=="queued"&&(t.Attempts>=taskMaxAttempts||!now.Before(t.Deadline)){state="rejected";code="PREFLIGHT_RETRIES_EXHAUSTED"}
 }else if t.State=="dispatching"{
  if state=="queued"&&t.Action=="release.distribute"{
   if t.Attempts>=taskMaxAttempts||!now.Before(t.Deadline){state,code="unknown","RELEASE_TRANSFER_RETRIES_EXHAUSTED"}
  }else if state!="confirmed"&&state!="unknown"&&(state!="rejected"||NativeScheduledResource(t.Action)==""){return ErrInvalidInput}
 }else{return ErrInvalidInput}
 if len(code)>64{return ErrInvalidInput}
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  // A worker that has lost its lease cannot settle a task even if the
  // periodic expiration scan has not yet run. A receipt can still reconcile
  // the unknown state through the separate proof path.
  if e:=transition(tx.Model(&ScheduledTask{}).Where("id = ? AND state = ? AND lease_token = ? AND lease_until > ?",t.ID,t.State,t.LeaseToken,now).UpdateColumn("lease_token",gorm.Expr("lease_token")));e!=nil{return e}
  return settleScheduled(tx,t,t.Actor,state,code,now,false)
 })
}
func(m *Management) ExpireScheduledTasks(ctx context.Context)error{
 now:=m.store.now().UTC()
 if e:=m.rejectBlockedScheduledTasks(ctx);e!=nil{return e}
 var tasks []ScheduledTask
 if e:=m.store.db.WithContext(ctx).Where("(state = ? AND deadline <= ?) OR (state IN ? AND lease_until <= ?)","queued",now,[]string{"claimed","dispatching"},now).Limit(100).Find(&tasks).Error;e!=nil{return e}
 for _,t:=range tasks{
  state,code:="rejected","QUEUE_EXPIRED"
  if t.State=="dispatching"{state,code="unknown","DISPATCH_LEASE_EXPIRED";if t.Action=="release.distribute"&&t.Attempts<taskMaxAttempts&&now.Before(t.Deadline){state,code="queued","RELEASE_TRANSFER_LEASE_EXPIRED"}}else if t.State=="claimed"&&t.Attempts<taskMaxAttempts&&now.Before(t.Deadline){state,code="queued","PREFLIGHT_LEASE_EXPIRED"}
  e:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{return settleScheduled(tx,t,t.Actor,state,code,now,true)})
  if e!=nil&&!errors.Is(e,ErrStateConflict){return e}
 }
 return nil
}
func(m *Management) CancelScheduledTask(ctx context.Context,actor,id string)error{
 if !validID(id)||!validActor(actor){return ErrInvalidInput}
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  var t ScheduledTask
  if e:=tx.Where("id = ? AND state IN ?",id,[]string{"queued","claimed"}).Take(&t).Error;e!=nil{if errors.Is(e,gorm.ErrRecordNotFound){return ErrStateConflict};return e}
  return settleScheduled(tx,t,actor,"cancelled","OPERATOR_CANCELLED",m.store.now().UTC(),false)
 })
}
func(m *Management) AcknowledgeScheduledUnknown(ctx context.Context,actor,id string)error{
 if !validID(id)||!validActor(actor){return ErrInvalidInput}
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  if e:=transition(tx.Model(&ScheduledTask{}).Where("id = ? AND state = ? AND acknowledged = ?",id,"unknown",false).Update("acknowledged",true));e!=nil{return e}
  var t ScheduledTask
  if e:=tx.Where("id = ?",id).Take(&t).Error;e!=nil{return e}
  return schedulerAudit(tx,t,actor,"acknowledged",m.store.now().UTC())
 })
}
func(m *Management) ScheduledTasks(ctx context.Context,batch,before,state string,limit int)([]ScheduledTask,error){
 v:=make([]ScheduledTask,0)
 if limit<1||limit>100||(batch!=""&&!validID(batch))||(before!=""&&!validID(before)){return v,ErrInvalidInput}
 switch state{case "","queued","claimed","dispatching","confirmed","unknown","rejected","cancelled":default:return v,ErrInvalidInput}
 db:=m.store.db.WithContext(ctx);q:=db.Model(&ScheduledTask{})
 if batch!=""{q=q.Where("batch_id = ?",batch)}
 if state!=""{q=q.Where("state = ?",state)}
 if before!=""{var a ScheduledTask;if e:=db.Where("id = ?",before).Take(&a).Error;e!=nil{return v,e};q=q.Where("(created_at < ? OR (created_at = ? AND id < ?))",a.CreatedAt,a.CreatedAt,a.ID)}
 e:=q.Order("created_at DESC,id DESC").Limit(limit).Find(&v).Error
 return v,e
}
