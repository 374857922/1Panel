package registry

import(
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "strconv"
 "strings"
 "regexp"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/google/uuid"
 "github.com/robfig/cron/v3"
 "gorm.io/gorm"
 "gorm.io/gorm/clause"
)

type ScheduledPolicyRequest struct{
 RequestID string `json:"requestId"`
 Action string `json:"action"`
 Confirm bool `json:"confirm,omitempty"`
 Targets []ScheduledTarget `json:"targets"`
 RunAt *time.Time `json:"runAt,omitempty"`
 IntervalSeconds int `json:"intervalSeconds"`
 Cron string `json:"cron,omitempty"`
}
type policyTarget struct{
 ScheduledTarget
 Generation uint64
}
type ScheduledPolicy struct{
 ID string `gorm:"primaryKey;size:36" json:"id"`
 Actor string `json:"actor"`
 Action string `json:"action"`
 Targets []byte `json:"-"`
 TargetCount int `json:"targetCount"`
 Digest string `json:"-"`
 IntervalSeconds int `json:"intervalSeconds"`
 Cron string `gorm:"size:128;not null;default:''" json:"cron,omitempty"`
 State string `gorm:"index:idx_fleet_policy_due,priority:1" json:"state"`
 NextAt time.Time `gorm:"index:idx_fleet_policy_due,priority:2" json:"nextAt"`
 LastBatchID string `json:"lastBatchId,omitempty"`
 LastCode string `json:"lastCode,omitempty"`
 CreatedAt time.Time `json:"createdAt"`
}
func(ScheduledPolicy)TableName()string{return "fleet_task_policies"}
func MigrateTaskPolicies(db *gorm.DB)error{return db.AutoMigrate(&ScheduledPolicy{})}

var policyCronPattern=regexp.MustCompile("^[0-9A-Za-z*/?, -]+$")
func parsePolicyCron(spec string)(cron.Schedule,error){
 if len(spec)==0||len(spec)>128||len(strings.Fields(spec))!=5||!policyCronPattern.MatchString(spec){return nil,ErrInvalidInput}
 parser:=cron.NewParser(cron.Minute|cron.Hour|cron.Dom|cron.Month|cron.Dow)
 schedule,e:=parser.Parse("CRON_TZ=UTC "+spec)
 if e!=nil{return nil,ErrInvalidInput}
 return schedule,nil
}
// Exactly one recurrence mode. UTC cron deliberately avoids ambiguous local
// clock/DST behavior and cannot contain arbitrary shell or timezone syntax.
func policyNext(interval int,spec string,from time.Time)(time.Time,error){
 if spec!=""{
  if interval!=0{return time.Time{},ErrInvalidInput}
  sch,e:=parsePolicyCron(spec);if e!=nil{return time.Time{},e}
  next:=sch.Next(from.UTC())
  if next.IsZero()||!next.After(from){return time.Time{},ErrInvalidInput}
  return next.UTC(),nil
 }
 if interval<300||interval>30*86400{return time.Time{},ErrInvalidInput}
 return from.Add(time.Duration(interval)*time.Second),nil
}

func(m *Management) CreateTaskPolicy(ctx context.Context,actor string,req ScheduledPolicyRequest)(ScheduledPolicy,error){
 var out ScheduledPolicy
 if !validActor(actor)||!validID(req.RequestID)||len(req.Targets)==0||len(req.Targets)>MaxBatchNodes{return out,ErrInvalidInput}
 seen:=map[string]bool{}
 req.Cron=strings.Join(strings.Fields(req.Cron)," ")
 if _,e:=policyNext(req.IntervalSeconds,req.Cron,m.store.now());e!=nil{return out,e}
 native:=req.Action=="backup.create"
 if native&&!req.Confirm{return out,ErrInvalidInput}
 for i,t:=range req.Targets{
  k:=t.NodeID+":"+t.ContainerID
  if len(t.After)!=0||!validID(t.NodeID)||seen[k]{return out,ErrInvalidInput}
  if native{
   if t.ContainerID!=""{return out,ErrInvalidInput}
   b,e:=CanonicalNativeTaskReference(req.Action,t.Body);if e!=nil{return out,e};req.Targets[i].Body=b
  }else if len(t.Body)!=0||!(fleet.ContainerAction{ID:t.ContainerID,Action:req.Action}).Valid(){return out,ErrInvalidInput}
  seen[k]=true
 }
 if req.RunAt!=nil{v:=req.RunAt.UTC();req.RunAt=&v}
 b,e:=json.Marshal(req);if e!=nil{return out,e}
 sum:=sha256.Sum256(b);digest:=hex.EncodeToString(sum[:])
 now:=m.store.now().UTC()
 e=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  p:=ScheduledPolicy{ID:req.RequestID,Actor:actor,Action:req.Action,TargetCount:len(req.Targets),Digest:digest,IntervalSeconds:req.IntervalSeconds,Cron:req.Cron,State:"active",NextAt:now,CreatedAt:now}
  r:=tx.Clauses(clause.OnConflict{DoNothing:true}).Create(&p)
  if r.Error!=nil{return r.Error}
  if r.RowsAffected==0{
   if e:=tx.Where("id = ?",p.ID).Take(&out).Error;e!=nil{return e}
   if out.Actor!=actor||out.Digest!=digest{return ErrStateConflict};return nil
  }
  if req.RunAt!=nil{
   if req.RunAt.Before(now.Add(-time.Minute))||req.RunAt.After(now.Add(30*24*time.Hour)){return ErrInvalidInput}
   if req.RunAt.After(now){p.NextAt=*req.RunAt}
  }
  if p.Cron!=""{next,e:=policyNext(0,p.Cron,p.NextAt.Add(-time.Nanosecond));if e!=nil{return e};p.NextAt=next}
  var count int64
  if e:=tx.Model(&ScheduledPolicy{}).Where("state = ?","active").Count(&count).Error;e!=nil{return e}
  if count>64{return ErrStateConflict}
  targets:=make([]policyTarget,0,len(req.Targets))
  for _,t:=range req.Targets{
   var n Node
   if e:=tx.Where("id = ? AND state = ?",t.NodeID,Approved).Take(&n).Error;e!=nil{return ErrStateConflict}
   targets=append(targets,policyTarget{ScheduledTarget:t,Generation:n.ProbeGeneration})
  }
  p.Targets,e=json.Marshal(targets);if e!=nil{return e}
  if e=tx.Model(&ScheduledPolicy{}).Where("id = ?",p.ID).Updates(map[string]any{"targets":p.Targets,"next_at":p.NextAt}).Error;e!=nil{return e}
  if e=tx.Create(&AuditEvent{Actor:actor,Action:"scheduler.policy.create",TargetID:p.ID,Outcome:"active",CreatedAt:now}).Error;e!=nil{return e}
  out=p;return nil
 })
 return out,e
}

func(m *Management) TaskPolicies(ctx context.Context,before string,limit int)([]ScheduledPolicy,error){
 out:=make([]ScheduledPolicy,0)
 if limit<1||limit>100||(before!=""&&!validID(before)){return out,ErrInvalidInput}
 q:=m.store.db.WithContext(ctx).Omit("targets")
 if before!=""{var p ScheduledPolicy;if e:=m.store.db.WithContext(ctx).Where("id = ?",before).Take(&p).Error;e!=nil{return out,e};q=q.Where("(created_at < ? OR (created_at = ? AND id < ?))",p.CreatedAt,p.CreatedAt,p.ID)}
 e:=q.Order("created_at DESC,id DESC").Limit(limit).Find(&out).Error;return out,e
}
func(m *Management) StopTaskPolicy(ctx context.Context,actor,id string)error{
 if !validID(id)||!validActor(actor){return ErrInvalidInput}
 _,e:=mutate(m,ctx,actor,"scheduler.policy.stop",func(s *Store)(bool,string,error){
  e:=transition(s.db.Model(&ScheduledPolicy{}).Where("id = ? AND state = ?",id,"active").Updates(map[string]any{"state":"stopped","last_code":"OPERATOR_STOPPED"}))
  return true,id,e
 });return e
}

// Materialize one occurrence transactionally. The policy cursor and queued
// batch commit together, so a crash cannot produce two batches for a slot.
// Missed intervals coalesce to at most one execution, with a one-hour grace.
// No overlapping occurrence is emitted while the prior batch is unresolved.
func(m *Management) MaterializeTaskPolicy(ctx context.Context)error{
 now:=m.store.now().UTC()
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  var p ScheduledPolicy
  if e:=tx.Where("state = ? AND next_at <= ?","active",now).Order("next_at,id").Take(&p).Error;e!=nil{if errors.Is(e,gorm.ErrRecordNotFound){return ErrNotFound};return e}
  var next time.Time
  if p.Cron!=""{
   var e error
   next,e=policyNext(p.IntervalSeconds,p.Cron,now);if e!=nil{return e}
  }else{
   if p.IntervalSeconds<300||p.IntervalSeconds>30*86400{return ErrInvalidInput}
   interval:=time.Duration(p.IntervalSeconds)*time.Second
   next=p.NextAt.Add((now.Sub(p.NextAt)/interval+1)*interval)
  }
  if e:=transition(tx.Model(&ScheduledPolicy{}).Where("id = ? AND state = ? AND next_at = ?",p.ID,"active",p.NextAt).Update("next_at",next));e!=nil{return e}
  update:=func(state,code,batch string)error{
   return tx.Model(&ScheduledPolicy{}).Where("id = ?",p.ID).Updates(map[string]any{"state":state,"last_code":code,"last_batch_id":batch}).Error
  }
  if now.Sub(p.NextAt)>time.Hour{return update("active","MISSED_WINDOW_SKIPPED",p.LastBatchID)}
  if p.LastBatchID!=""{
   var pending int64
   if e:=tx.Model(&ScheduledTask{}).Where("batch_id = ? AND (state IN ? OR (state = ? AND acknowledged = ?))",p.LastBatchID,[]string{"queued","claimed","dispatching"},"unknown",false).Count(&pending).Error;e!=nil{return e}
   if pending>0{return update("active","PREVIOUS_OCCURRENCE_UNRESOLVED",p.LastBatchID)}
  }
  var targets []policyTarget
  if json.Unmarshal(p.Targets,&targets)!=nil||len(targets)==0||len(targets)!=p.TargetCount{return update("stopped","POLICY_INVALID",p.LastBatchID)}
  policyID,e:=uuid.Parse(p.ID);if e!=nil||policyID==uuid.Nil{return update("stopped","POLICY_INVALID",p.LastBatchID)}
  req:=ScheduledBatchRequest{RequestID:uuid.NewSHA1(policyID,[]byte(strconv.FormatInt(p.NextAt.UnixNano(),10))).String(),Action:p.Action,Confirm:p.Action=="backup.create"}
  for _,t:=range targets{
   var n Node
   e:=tx.Where("id = ? AND state = ? AND probe_generation = ?",t.NodeID,Approved,t.Generation).Take(&n).Error
   if errors.Is(e,gorm.ErrRecordNotFound){return update("stopped","NODE_IDENTITY_CHANGED",p.LastBatchID)}
   if e!=nil{return e}
   req.Targets=append(req.Targets,t.ScheduledTarget)
  }
  nested:=&Management{store:&Store{db:tx,now:m.store.now}}
  if _,e:=nested.EnqueueScheduledBatch(ctx,p.Actor,req);e!=nil{
   if errors.Is(e,ErrStateConflict){return update("active","QUEUE_UNAVAILABLE_SKIPPED",p.LastBatchID)}
   return e
  }
  if e:=tx.Create(&AuditEvent{Actor:p.Actor,Action:"scheduler.policy.trigger",TargetID:p.ID,ResourceID:req.RequestID,Outcome:"queued",CreatedAt:now}).Error;e!=nil{return e}
  return update("active","QUEUED",req.RequestID)
 })
}
