package registry

import (
	"context"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Operation struct {
	ID string `gorm:"primaryKey;size:36" json:"id"`
	NodeID string `gorm:"not null;size:36;index" json:"nodeId"`
	ContainerID string `gorm:"not null;size:64" json:"containerId"`
	ResourceType string `gorm:"size:32" json:"resourceType,omitempty"`
	ResourceID string `gorm:"size:128" json:"resourceId,omitempty"`
	Actor string `gorm:"not null;size:128" json:"actor"`
	Action string `gorm:"not null;size:16" json:"action"`
	State string `gorm:"not null;size:16" json:"state"`
	CreatedAt time.Time `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	TotalBytes *int64 `json:"totalBytes,omitempty"`
	AcknowledgedBytes *int64 `json:"acknowledgedBytes,omitempty"`
}
func(Operation)TableName()string{return "fleet_operations"}
func MigrateOperations(db *gorm.DB)error{return db.AutoMigrate(&Operation{})}
func MigrateNativeOperations(db *gorm.DB)error{return db.AutoMigrate(&Operation{})}

// BeginOperation durably records intent before any side effect. A disabled,
// revoked or changed-generation node cannot start a new operation.
func(m *Management)BeginOperation(ctx context.Context,actor string,node Node,a fleet.ContainerAction)(Operation,error){
	if !validActor(actor)||!validID(node.ID)||!a.Valid(){return Operation{},ErrInvalidInput}
	op:=Operation{ID:uuid.NewString(),NodeID:node.ID,ContainerID:a.ID,ResourceType:"container",ResourceID:a.ID,Actor:actor,Action:a.Action,State:"started",CreatedAt:m.store.now().UTC()}
	err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		r:=tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",node.ID,Approved,node.ProbeGeneration).UpdateColumn("probe_generation",gorm.Expr("probe_generation"))
		if e:=transition(r);e!=nil{return e}
		if e:=tx.Create(&op).Error;e!=nil{return e}
		// Record intent before the remote side effect. If the audit insert
		// fails, the operation is not created and the caller must not execute it.
		return tx.Create(&AuditEvent{
			Actor: actor,
			Action: "docker."+a.Action+".started",
			TargetID: node.ID,
			ResourceType: "container",
			ResourceID: a.ID,
			OperationID: op.ID,
			Outcome: "started",
			CreatedAt: op.CreatedAt,
		}).Error
	})
	if err!=nil{return Operation{},err}
	return op,nil
}
func(m *Management)FinishOperation(ctx context.Context,id,state string)error{
	return m.finishOperation(ctx,id,state,false)
}

// ReconcileNativeOperation records an outcome verified by the native task API.
// It never dispatches or retries the original mutation.
func(m *Management) ReconcileNativeOperation(ctx context.Context,id,state string)error{
	if state!="confirmed"&&state!="rejected"{return ErrInvalidInput}
	return m.finishOperation(ctx,id,state,true)
}
func(m *Management)finishOperation(ctx context.Context,id,state string,verified bool)error{
	if !validID(id)||(state!="confirmed"&&state!="unknown"&&state!="rejected"&&state!="submitted"){return ErrInvalidInput}
	return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		var op Operation
		states:=[]string{"started","submitted"}
		if verified{states=append(states,"unknown")}
		if err:=tx.Where("id = ? AND state IN ?",id,states).Take(&op).Error;err!=nil{
			if err==gorm.ErrRecordNotFound{return ErrStateConflict}
			return err
		}
		if verified{
			// Scheduled native tasks own their operation outcome transaction.
			if op.ID==op.ResourceID{return ErrStateConflict}
			if op.ResourceType!="compose"&&op.ResourceType!="app"&&op.ResourceType!="backup"||!validID(op.ResourceID){return ErrInvalidInput}
		}
		if op.State=="submitted"&&state=="submitted"{return nil}
		now:=m.store.now().UTC()
		var finished *time.Time
		if state!="submitted"{finished=&now}
		if err:=transition(tx.Model(&Operation{}).Where("id = ? AND state = ?",id,op.State).Updates(map[string]any{"state":state,"finished_at":finished}));err!=nil{return err}
		// The terminal outcome and its audit event are committed atomically.
		return tx.Create(&AuditEvent{
			Actor: op.Actor,
			Action: operationAuditAction(op,state),
			TargetID: op.NodeID,
			ResourceType: op.ResourceType,
			ResourceID: op.ResourceID,
			OperationID: op.ID,
			Outcome: state,
			CreatedAt: now,
		}).Error
	})
}
func(m *Management)Operations(ctx context.Context,node string,limit int)([]Operation,error){
	if !validID(node)||limit<1||limit>100{return nil,ErrInvalidInput}
	items:=make([]Operation,0)
	err:=m.store.db.WithContext(ctx).Where("node_id = ?",node).Order("created_at DESC, id DESC").Limit(limit).Find(&items).Error
	return items,err
}
 
func operationAuditAction(op Operation,state string)string{prefix:=op.ResourceType;if prefix==""||prefix=="container"{prefix="docker"};return prefix+"."+op.Action+"."+state}

func(m *Management)BeginNativeOperation(ctx context.Context,actor string,node Node,resourceType,action,resourceID string)(Operation,error){
	if !validActor(actor)||!validID(node.ID)||len(resourceType)==0||len(resourceType)>32||len(action)==0||len(action)>16||len(resourceID)>128{return Operation{},ErrInvalidInput}
	for _,r:=range resourceType+action{if !(r>='a'&&r<='z'||r>='0'&&r<='9'||r=='-'||r=='_'){return Operation{},ErrInvalidInput}}
	op:=Operation{ID:uuid.NewString(),NodeID:node.ID,ContainerID:"",ResourceType:resourceType,ResourceID:resourceID,Actor:actor,Action:action,State:"started",CreatedAt:m.store.now().UTC()}
	err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		guard:=tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",node.ID,Approved,node.ProbeGeneration).UpdateColumn("probe_generation",gorm.Expr("probe_generation"))
		if err:=transition(guard);err!=nil{return err}
		if err:=tx.Create(&op).Error;err!=nil{return err}
		return tx.Create(&AuditEvent{Actor:actor,Action:resourceType+"."+action+".started",TargetID:node.ID,ResourceType:resourceType,ResourceID:resourceID,OperationID:op.ID,Outcome:"started",CreatedAt:op.CreatedAt}).Error
	})
	if err!=nil{return Operation{},err};return op,nil
}

func(m *Management) Operation(ctx context.Context,node,id string)(Operation,error){
	if !validID(node)||!validID(id){return Operation{},ErrInvalidInput}
	var op Operation
	err:=m.store.db.WithContext(ctx).Where("id = ? AND node_id = ?",id,node).Take(&op).Error
	if err==gorm.ErrRecordNotFound{return Operation{},ErrNotFound}
	return op,err
}

type OperationSearch struct {
	NodeID, State, ResourceType, Before string
	Limit int
}
type OperationRow struct {
	Operation
	NodeName string `json:"nodeName"`
	NodeDisplayName string `json:"nodeDisplayName"`
}
type OperationPage struct {
	Items []OperationRow `json:"items"`
	NextBefore string `json:"nextBefore,omitempty"`
}

// SearchOperations provides stable keyset pagination over persisted intent
// and outcomes, including records of deleted nodes. Payloads are not retained.
func(m *Management) SearchOperations(ctx context.Context,s OperationSearch)(OperationPage,error){
	out:=OperationPage{Items:make([]OperationRow,0)}
	if s.Limit<1||s.Limit>100||(s.NodeID!=""&&!validID(s.NodeID))||(s.Before!=""&&!validID(s.Before)){return out,ErrInvalidInput}
	switch s.State{case "","queued","started","submitted","confirmed","rejected","unknown":default:return out,ErrInvalidInput}
	switch s.ResourceType{case "","container","compose","app","backup","file","agent","network","firewall":default:return out,ErrInvalidInput}
	db:=m.store.db.WithContext(ctx)
	q:=db.Table("fleet_operations AS o").Select("o.*, COALESCE(n.name, '') AS node_name, COALESCE(n.display_name, '') AS node_display_name").Joins("LEFT JOIN fleet_nodes AS n ON n.id = o.node_id")
	if s.NodeID!=""{q=q.Where("o.node_id = ?",s.NodeID)}
	if s.State!=""{q=q.Where("o.state = ?",s.State)}
	if s.ResourceType!=""{q=q.Where("o.resource_type = ?",s.ResourceType)}
	if s.Before!=""{
		var anchor Operation
		if err:=db.Where("id = ?",s.Before).Take(&anchor).Error;err!=nil{
			if err==gorm.ErrRecordNotFound{return out,ErrInvalidInput};return out,err
		}
		q=q.Where("(o.created_at < ? OR (o.created_at = ? AND o.id < ?))",anchor.CreatedAt,anchor.CreatedAt,anchor.ID)
	}
	if err:=q.Order("o.created_at DESC, o.id DESC").Limit(s.Limit+1).Scan(&out.Items).Error;err!=nil{return out,err}
	if len(out.Items)>s.Limit{out.Items=out.Items[:s.Limit];out.NextBefore=out.Items[len(out.Items)-1].ID}
	return out,nil
}

// MigrateFileProgress is a separate migration for existing installations.
func MigrateFileProgress(db *gorm.DB) error { return db.AutoMigrate(&Operation{}) }

// RecordFileProgress atomically checkpoints the paired source/destination
// records. Never advance terminal operations or regress acknowledged bytes.
func(m *Management) RecordFileProgress(ctx context.Context,sourceID,destinationID string,total,acknowledged int64)error{
	if !validID(sourceID)||!validID(destinationID)||sourceID==destinationID||total<0||acknowledged<0||acknowledged>total{return ErrInvalidInput}
	return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		for _,item:=range []struct{id,action string}{{sourceID,"copy-out"},{destinationID,"copy-in"}}{
			r:=tx.Model(&Operation{}).Where("id = ? AND resource_type = ? AND action = ? AND state = ?",item.id,"file",item.action,"started").
				Where("(total_bytes IS NULL OR total_bytes = ?) AND (acknowledged_bytes IS NULL OR acknowledged_bytes <= ?)",total,acknowledged).
				Updates(map[string]any{"total_bytes":total,"acknowledged_bytes":acknowledged})
			if err:=transition(r);err!=nil{return err}
		}
		return nil
	})
}

// PendingNativeOperations is a bounded keyset scan of durable native intents.
// Only already-recorded task IDs may be reconciled; never replay a mutation.
func(m *Management) PendingNativeOperations(ctx context.Context,after string,limit int)([]Operation,error){
	if limit<1||limit>100||(after!=""&&!validID(after)){return nil,ErrInvalidInput}
	items:=make([]Operation,0)
	q:=m.store.db.WithContext(ctx).Where("state IN ? AND resource_type IN ? AND length(resource_id) = 36 AND id <> resource_id",[]string{"started","submitted","unknown"},[]string{"compose","app","backup"})
	if after!=""{q=q.Where("id > ?",after)}
	err:=q.Order("id ASC").Limit(limit).Find(&items).Error
	return items,err
}
