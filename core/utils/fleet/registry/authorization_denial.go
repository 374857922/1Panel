package registry

import (
	"context"
	"errors"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
)

// DenialCredential is available only for disabled/revoked nodes. It is
// strictly for pushing a signed denial over the dedicated lease endpoint.
// Never pass this authorization to ordinary health, terminal or proxy code.
func(m *Management) DenialCredential(ctx context.Context,id string)(AgentCredential,error){
	var cred AgentCredential
	if !validID(id){return cred,ErrInvalidInput}
	err:=m.store.db.WithContext(ctx).Where("node_id = ? AND EXISTS (SELECT 1 FROM fleet_nodes WHERE id = ? AND state IN ?)",id,id,[]string{Disabled,Revoked}).Take(&cred).Error
	if errors.Is(err,gorm.ErrRecordNotFound){err=ErrNotFound}
	return cred,err
}
func(m *Management) AuthorizeDenialPeer(ctx context.Context,id,fp string)error{
	if !validID(id)||len(fp)!=64{return fleet.ErrPeerDenied}
	now:=m.store.now().UTC()
	var count int64
	err:=m.store.db.WithContext(ctx).Table("fleet_agent_credentials AS c").
		Joins("JOIN fleet_nodes AS n ON n.id = c.node_id").
		Where("n.id = ? AND n.state IN ? AND c.fingerprint = ? AND c.not_before <= ? AND c.not_after > ?",id,[]string{Disabled,Revoked},fp,now,now).Count(&count).Error
	if err!=nil||count!=1{return fleet.ErrPeerDenied}
	return nil
}
