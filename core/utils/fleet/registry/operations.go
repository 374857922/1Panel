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
	if !validID(id)||(state!="confirmed"&&state!="unknown"&&state!="rejected"&&state!="submitted"){return ErrInvalidInput}
	return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		var op Operation
		if err:=tx.Where("id = ? AND state IN ?",id,[]string{"started","submitted"}).Take(&op).Error;err!=nil{
			if err==gorm.ErrRecordNotFound{return ErrStateConflict}
			return err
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
