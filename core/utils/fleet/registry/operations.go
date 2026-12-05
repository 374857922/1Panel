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
	Actor string `gorm:"not null;size:128" json:"actor"`
	Action string `gorm:"not null;size:16" json:"action"`
	State string `gorm:"not null;size:16" json:"state"`
	CreatedAt time.Time `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}
func(Operation)TableName()string{return "fleet_operations"}
func MigrateOperations(db *gorm.DB)error{return db.AutoMigrate(&Operation{})}

// BeginOperation durably records intent before any side effect. A disabled,
// revoked or changed-generation node cannot start a new operation.
func(m *Management)BeginOperation(ctx context.Context,actor string,node Node,a fleet.ContainerAction)(Operation,error){
	if !validActor(actor)||!validID(node.ID)||!a.Valid(){return Operation{},ErrInvalidInput}
	op:=Operation{ID:uuid.NewString(),NodeID:node.ID,ContainerID:a.ID,Actor:actor,Action:a.Action,State:"started",CreatedAt:m.store.now().UTC()}
	err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		r:=tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",node.ID,Approved,node.ProbeGeneration).UpdateColumn("probe_generation",gorm.Expr("probe_generation"))
		if e:=transition(r);e!=nil{return e}
		return tx.Create(&op).Error
	})
	if err!=nil{return Operation{},err}
	return op,nil
}
func(m *Management)FinishOperation(ctx context.Context,id,state string)error{
	if !validID(id)||(state!="confirmed"&&state!="unknown"){return ErrInvalidInput}
	return transition(m.store.db.WithContext(ctx).Model(&Operation{}).Where("id = ? AND state = ?",id,"started").Updates(map[string]any{"state":state,"finished_at":m.store.now().UTC()}))
}
func(m *Management)Operations(ctx context.Context,node string,limit int)([]Operation,error){
	if !validID(node)||limit<1||limit>100{return nil,ErrInvalidInput}
	items:=make([]Operation,0)
	err:=m.store.db.WithContext(ctx).Where("node_id = ?",node).Order("created_at DESC, id DESC").Limit(limit).Find(&items).Error
	return items,err
}
