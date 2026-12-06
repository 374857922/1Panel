package registry

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const FileJobRunLimit = 30 * time.Minute
const fileJobQueueLimit = 64
const fileJobQueueTTL = time.Hour

// FileJob contains only the explicit copy intent, never browser credentials.
type FileJob struct {
	ID string `gorm:"primaryKey;size:36" json:"id"`
	SourceNodeID string `gorm:"size:36;not null" json:"sourceNodeId"`
	DestinationNodeID string `gorm:"size:36;not null" json:"destinationNodeId"`
	SourceGeneration uint64 `json:"-"`
	DestinationGeneration uint64 `json:"-"`
	SourceOperationID string `gorm:"size:36;not null" json:"sourceOperationId"`
	DestinationOperationID string `gorm:"size:36;not null" json:"destinationOperationId"`
	SourcePath string `json:"sourcePath"`
	DestinationDir string `json:"destinationDir"`
	Overwrite bool `json:"overwrite"`
	Size int64 `json:"size"`
	Actor string `gorm:"size:128" json:"actor"`
	State string `gorm:"size:16;index" json:"state"`
	CreatedAt time.Time `json:"createdAt"`
	Deadline time.Time `gorm:"index" json:"deadline"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	SHA256 string `gorm:"size:64" json:"sha256,omitempty"`
	SourceSHA256 string `gorm:"size:64" json:"-"`
}

func (FileJob) TableName() string { return "fleet_file_jobs" }
func MigrateFileJobs(db *gorm.DB) error { return db.AutoMigrate(&FileJob{}) }

func validJobPath(p string) bool {
	return len(p)>1 && len(p)<=4096 && strings.HasPrefix(p,"/") && path.Clean(p)==p && !strings.ContainsRune(p,0)
}

// EnqueueFileJob atomically persists the job and BOTH operation/audit rows.
// The first write serializes enqueue transactions on the supported SQLite Core.
func (m *Management) EnqueueFileJob(ctx context.Context, actor string, src,dst Node, source,dir string, overwrite bool,size int64)(FileJob,error){
	if !validActor(actor)||!validID(src.ID)||!validID(dst.ID)||src.ID==dst.ID||!validJobPath(source)||!validJobPath(dir)||size<0||size>(4<<30)-(1<<20){return FileJob{},ErrInvalidInput}
	now:=m.store.now().UTC()
	job:=FileJob{ID:uuid.NewString(),SourceNodeID:src.ID,DestinationNodeID:dst.ID,SourceGeneration:src.ProbeGeneration,DestinationGeneration:dst.ProbeGeneration,SourceOperationID:uuid.NewString(),DestinationOperationID:uuid.NewString(),SourcePath:source,DestinationDir:dir,Overwrite:overwrite,Size:size,Actor:actor,State:"queued",CreatedAt:now,Deadline:now.Add(fileJobQueueTTL)}
	err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		for _,n:=range []Node{src,dst}{
			if err:=transition(tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",n.ID,Approved,n.ProbeGeneration).UpdateColumn("probe_generation",gorm.Expr("probe_generation")));err!=nil{return err}
		}
		var count int64
		if err:=tx.Model(&FileJob{}).Where("state IN ?",[]string{"queued","running"}).Count(&count).Error;err!=nil{return err}
		if count>=fileJobQueueLimit{return ErrStateConflict}
		// Prevent overlapping background writes to the same exact path.
		var active []FileJob
		if err:=tx.Where("destination_node_id = ? AND state IN ?",dst.ID,[]string{"queued","running"}).Find(&active).Error;err!=nil{return err}
		for _,j:=range active{if path.Join(j.DestinationDir,path.Base(j.SourcePath))==path.Join(dir,path.Base(source)){return ErrStateConflict}}
		if err:=tx.Create(&job).Error;err!=nil{return err}
		zero:=int64(0)
		for _,v:=range []struct{id,node,action string}{{job.SourceOperationID,src.ID,"copy-out"},{job.DestinationOperationID,dst.ID,"copy-in"}}{
			op:=Operation{ID:v.id,NodeID:v.node,ResourceType:"file",ResourceID:job.ID,Actor:actor,Action:v.action,State:"queued",CreatedAt:now,TotalBytes:&size,AcknowledgedBytes:&zero}
			if err:=tx.Create(&op).Error;err!=nil{return err}
			if err:=tx.Create(&AuditEvent{Actor:actor,Action:operationAuditAction(op,"queued"),TargetID:op.NodeID,ResourceType:"file",ResourceID:job.ID,OperationID:op.ID,Outcome:"queued",CreatedAt:now}).Error;err!=nil{return err}
		}
		return nil
	})
	if err!=nil{return FileJob{},err}
	return job,nil
}

func(m *Management) FileJob(ctx context.Context,id string)(FileJob,error){
	if !validID(id){return FileJob{},ErrInvalidInput}
	var job FileJob
	err:=m.store.db.WithContext(ctx).Where("id = ?",id).Take(&job).Error
	if err==gorm.ErrRecordNotFound{return job,ErrNotFound}
	return job,err
}

// Claim is compare-and-set, never a retry of an already dispatched operation.
func(m *Management) ClaimFileJob(ctx context.Context)(FileJob,error){
	now:=m.store.now().UTC()
	var job FileJob
	err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		// A single worker lane across Core processes. An expired running job
		// must be settled as unknown before another write is dispatched.
		var active int64
		if err:=tx.Model(&FileJob{}).Where("state = ?","running").Count(&active).Error;err!=nil{return err}
		if active>0{return ErrNotFound}
		q:=tx.Where("state = ? AND deadline > ?","queued",now)
		if tx.Migrator().HasTable(&ScheduledTask{}){
			q=q.Where("NOT EXISTS (SELECT 1 FROM fleet_scheduled_tasks t WHERE (t.node_id = fleet_file_jobs.source_node_id OR t.node_id = fleet_file_jobs.destination_node_id) AND (t.state IN ('claimed','dispatching') OR (t.state = 'unknown' AND t.acknowledged = ?)))",false)
		}
		if err:=q.Order("created_at ASC,id ASC").Take(&job).Error;err!=nil{return err}
		if err:=transition(tx.Model(&FileJob{}).Where("id = ? AND state = ?",job.ID,"queued").Updates(map[string]any{"state":"running","deadline":now.Add(FileJobRunLimit+5*time.Minute)}));err!=nil{return err}
		for _,id:=range []string{job.SourceOperationID,job.DestinationOperationID}{
			if err:=transition(tx.Model(&Operation{}).Where("id = ? AND state = ?",id,"queued").Update("state","started"));err!=nil{return err}
		}
		job.State="running";job.Deadline=now.Add(FileJobRunLimit+5*time.Minute)
		return nil
	})
	if err==gorm.ErrRecordNotFound{return FileJob{},ErrNotFound}
	if err!=nil{return FileJob{},err}
	return job,nil
}

func(m *Management) finishFileJob(ctx context.Context,id,from,to,digest string,expired bool)error{
	now:=m.store.now().UTC()
	return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		q:=tx.Model(&FileJob{}).Where("id = ? AND state = ?",id,from)
		if expired{q=q.Where("deadline <= ?",now)}
		if err:=transition(q.Updates(map[string]any{"state":to,"finished_at":now,"sha256":digest}));err!=nil{return err}
		var job FileJob
		if err:=tx.Where("id = ?",id).Take(&job).Error;err!=nil{return err}
		if to=="confirmed"&&job.SourceSHA256!=""&&job.SourceSHA256!=digest{return ErrStateConflict}
		opFrom:="started";if from=="queued"{opFrom="queued"}
		opTo:=to;if to=="cancelled"{opTo="rejected"}
		for _,id:=range []string{job.SourceOperationID,job.DestinationOperationID}{
			var op Operation
			if err:=tx.Where("id = ? AND state = ?",id,opFrom).Take(&op).Error;err!=nil{return err}
			if to=="confirmed"&&(op.AcknowledgedBytes==nil||*op.AcknowledgedBytes!=job.Size){return ErrStateConflict}
			if err:=transition(tx.Model(&Operation{}).Where("id = ? AND state = ?",id,opFrom).Updates(map[string]any{"state":opTo,"finished_at":now}));err!=nil{return err}
			if err:=tx.Create(&AuditEvent{Actor:job.Actor,Action:operationAuditAction(op,to),TargetID:op.NodeID,ResourceType:"file",ResourceID:job.ID,OperationID:op.ID,Outcome:to,CreatedAt:now}).Error;err!=nil{return err}
		}
		return nil
	})
}

func(m *Management) FinishFileJob(ctx context.Context,id,state,digest string)error{
	if !validID(id)||(state!="confirmed"&&state!="rejected"&&state!="unknown"){return ErrInvalidInput}
	if state=="confirmed"{if !validFileDigest(digest){return ErrInvalidInput}}else{digest=""}
	return m.finishFileJob(ctx,id,"running",state,digest,false)
}
func(m *Management) CancelFileJob(ctx context.Context,id string)error{
	if !validID(id){return ErrInvalidInput}
	return m.finishFileJob(ctx,id,"queued","cancelled","",false)
}

// Expired queued jobs never execute. Expired running jobs are unknown,
// not queued again: a lost ACK may hide a successful final rename.
func(m *Management) ExpireFileJobs(ctx context.Context)error{
	var jobs []FileJob
	if err:=m.store.db.WithContext(ctx).Where("state IN ? AND deadline <= ?",[]string{"queued","running"},m.store.now().UTC()).Limit(fileJobQueueLimit).Find(&jobs).Error;err!=nil{return err}
	for _,job:=range jobs{
		state:="unknown";if job.State=="queued"{state="rejected"}
		if err:=m.finishFileJob(ctx,job.ID,job.State,state,"",true);err!=nil&&err!=ErrStateConflict{return err}
	}
	return nil
}


func MigrateFileResume(db *gorm.DB)error{return db.AutoMigrate(&FileJob{})}

func validFileDigest(digest string)bool{
	if len(digest)!=64{return false}
	for _,r:=range digest{if !(r>='0'&&r<='9'||r>='a'&&r<='f'){return false}}
	return true
}

// Record the source digest before the first write. Once set it cannot change.
func(m *Management) RecordFileSourceDigest(ctx context.Context,id,digest string)error{
	if !validID(id)||!validFileDigest(digest){return ErrInvalidInput}
	return transition(m.store.db.WithContext(ctx).Model(&FileJob{}).
		Where("id = ? AND state = ? AND overwrite = ? AND (source_sha256 IS NULL OR source_sha256 = '' OR source_sha256 = ?)",id,"running",false,digest).
		Update("source_sha256",digest))
}

// Resume is an explicit operator decision; it cannot overwrite a published
// destination or silently replay an overwrite job. Byte counters restart at
// zero and advance only after checking the surviving native stage.
func(m *Management) ResumeFileJob(ctx context.Context,actor,id string)error{
	if !validID(id)||!validActor(actor){return ErrInvalidInput}
	now:=m.store.now().UTC()
	return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		if err:=transition(tx.Model(&FileJob{}).Where("id = ? AND state = ? AND overwrite = ? AND size > 0 AND length(source_sha256) = 64",id,"unknown",false).
			Updates(map[string]any{"state":"queued","deadline":now.Add(fileJobQueueTTL),"finished_at":nil,"sha256":""}));err!=nil{return err}
		var job FileJob
		if err:=tx.Where("id = ?",id).Take(&job).Error;err!=nil{return err}
		for _,n:=range []struct{id string;generation uint64}{{job.SourceNodeID,job.SourceGeneration},{job.DestinationNodeID,job.DestinationGeneration}}{
			if err:=transition(tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",n.id,Approved,n.generation).UpdateColumn("probe_generation",gorm.Expr("probe_generation")));err!=nil{return err}
		}
		var count int64
		if err:=tx.Model(&FileJob{}).Where("state IN ?",[]string{"queued","running"}).Count(&count).Error;err!=nil{return err}
		if count>fileJobQueueLimit{return ErrStateConflict}
		var active []FileJob
		if err:=tx.Where("id <> ? AND destination_node_id = ? AND state IN ?",id,job.DestinationNodeID,[]string{"queued","running"}).Find(&active).Error;err!=nil{return err}
		for _,j:=range active{if path.Join(j.DestinationDir,path.Base(j.SourcePath))==path.Join(job.DestinationDir,path.Base(job.SourcePath)){return ErrStateConflict}}
		for _,opID:=range []string{job.SourceOperationID,job.DestinationOperationID}{
			var op Operation
			if err:=tx.Where("id = ? AND state = ?",opID,"unknown").Take(&op).Error;err!=nil{return err}
			if err:=transition(tx.Model(&Operation{}).Where("id = ? AND state = ?",opID,"unknown").Updates(map[string]any{"state":"queued","finished_at":nil,"acknowledged_bytes":0}));err!=nil{return err}
			if err:=tx.Create(&AuditEvent{Actor:actor,Action:operationAuditAction(op,"resume"),TargetID:op.NodeID,ResourceType:"file",ResourceID:job.ID,OperationID:op.ID,Outcome:"queued",CreatedAt:now}).Error;err!=nil{return err}
		}
		return nil
	})
}
