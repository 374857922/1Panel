package registry

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
)

// StagedAgentRotation is public certificate material only. A staged pin is
// never accepted by the normal privileged native proxy or monitoring path.
type StagedAgentRotation struct {
	NodeID string `gorm:"primaryKey;size:36" json:"nodeId"`
	PreviousFingerprint string `gorm:"not null;size:64" json:"previousFingerprint"`
	Fingerprint string `gorm:"not null;uniqueIndex;size:64" json:"fingerprint"`
	Certificate []byte `gorm:"not null" json:"-"`
	NotBefore time.Time
	NotAfter time.Time
	CreatedAt time.Time
}
func (StagedAgentRotation) TableName()string{return "fleet_staged_agent_rotations"}
func MigrateCertificateRotations(db *gorm.DB)error{return db.AutoMigrate(&StagedAgentRotation{})}

func (m *Management) StageAgentRotation(ctx context.Context,actor,id,cp string,ca *fleet.CertificateAuthority,ttl time.Duration,previous string)(StagedAgentRotation,error){
	if !validID(id)||!validID(cp)||ca==nil||len(previous)!=64{return StagedAgentRotation{},ErrInvalidInput}
	return mutate(m,ctx,actor,"certificate.stage",func(s *Store)(StagedAgentRotation,string,error){
		var zero StagedAgentRotation
		now:=s.now().UTC().Truncate(time.Second)
		if err:=transition(s.db.Model(&Node{}).Where("id = ? AND state = ?",id,Approved).Update("updated_at",now));err!=nil{return zero,id,err}
		var n Node
		if err:=s.db.Where("id = ?",id).Take(&n).Error;err!=nil{return zero,id,err}
		var old AgentCredential
		if err:=s.db.Where("node_id = ? AND fingerprint = ?",id,previous).Take(&old).Error;err!=nil{return zero,id,ErrStateConflict}
		target,err:=fleet.ParseAgentEndpoint(n.Endpoint)
		if err!=nil||target.URL()!=n.Endpoint{return zero,id,ErrInvalidInput}
		verifyAt:=now
		if !verifyAt.Before(old.NotAfter){verifyAt=old.NotAfter.Add(-time.Second)}
		oldFP,err:=fleet.CertificateFingerprint(old.Certificate)
		if err!=nil||oldFP!=old.Fingerprint||fleet.VerifyAgentCertificate(old.Certificate,ca.CertificatePEM(),cp,id,target.Address(),verifyAt)!=nil{return zero,id,ErrStateConflict}
		var v StagedAgentRotation
		err=s.db.Where("node_id = ?",id).Take(&v).Error
		if err==nil{
			if v.PreviousFingerprint!=previous||!now.Before(v.NotAfter){return zero,id,ErrStateConflict}
			fp,e:=fleet.CertificateFingerprint(v.Certificate)
			if e!=nil||fp!=v.Fingerprint||fleet.VerifyAgentCertificate(v.Certificate,ca.CertificatePEM(),cp,id,target.Address(),now)!=nil{return zero,id,ErrStateConflict}
			return v,id,nil
		}
		if !errors.Is(err,gorm.ErrRecordNotFound){return zero,id,err}
		csr,fp,err:=fleet.ValidateEnrollmentCSR(n.CSR)
		if err!=nil||fp!=n.CSRFingerprint{return zero,id,ErrStateConflict}
		cert,err:=ca.IssueAgentCertificate(csr,cp,id,target.Address(),now,ttl)
		if err!=nil{return zero,id,err}
		block,_:=pem.Decode(cert)
		if block==nil{return zero,id,fleet.ErrInvalidCertificate}
		leaf,err:=x509.ParseCertificate(block.Bytes)
		if err!=nil||!leaf.NotBefore.After(old.NotBefore){return zero,id,ErrStateConflict}
		fp,err=fleet.CertificateFingerprint(cert)
		if err!=nil{return zero,id,err}
		v=StagedAgentRotation{NodeID:id,PreviousFingerprint:previous,Fingerprint:fp,Certificate:cert,NotBefore:leaf.NotBefore,NotAfter:leaf.NotAfter,CreatedAt:now}
		err=s.db.Create(&v).Error
		return v,id,err
	})
}

func (m *Management) GetStagedAgentRotation(ctx context.Context,id string)(StagedAgentRotation,error){
	var v StagedAgentRotation
	if !validID(id){return v,ErrInvalidInput}
	err:=m.store.db.WithContext(ctx).Where("node_id = ?",id).Take(&v).Error
	if errors.Is(err,gorm.ErrRecordNotFound){err=ErrNotFound}
	return v,err
}

// AuthorizeStagedAgentProbe is only passed to the dedicated read-only health
// client. It must never be used for the generic Agent API bridge.
func (m *Management) AuthorizeStagedAgentProbe(ctx context.Context,id,fp string)error{
	if !validID(id)||len(fp)!=64{return fleet.ErrPeerDenied}
	var count int64
	now:=m.store.now().UTC()
	err:=m.store.db.WithContext(ctx).Table("fleet_staged_agent_rotations AS r").
		Joins("JOIN fleet_nodes AS n ON n.id = r.node_id").
		Joins("JOIN fleet_agent_credentials AS c ON c.node_id = r.node_id AND c.fingerprint = r.previous_fingerprint").
		Where("r.node_id = ? AND r.fingerprint = ? AND n.state = ? AND r.not_before <= ? AND r.not_after > ?",id,fp,Approved,now,now).Count(&count).Error
	if err!=nil||count!=1{return fleet.ErrPeerDenied}
	return nil
}

// CommitAgentRotation is internal: the caller must first prove the staged
// fingerprint over a fresh, candidate-pinned mTLS health connection. CAS
// checks the old active pin and current node state again inside the transaction.
func (m *Management) CommitAgentRotation(ctx context.Context,actor,id,previous,fp string)error{
	if !validID(id)||len(previous)!=64||len(fp)!=64{return ErrInvalidInput}
	_,err:=mutate(m,ctx,actor,"certificate.commit",func(s *Store)(bool,string,error){
		now:=s.now().UTC()
		if err:=transition(s.db.Model(&Node{}).Where("id = ? AND state = ?",id,Approved).Update("updated_at",now));err!=nil{return false,id,err}
		var v StagedAgentRotation
		if err:=s.db.Where("node_id = ? AND previous_fingerprint = ? AND fingerprint = ? AND not_before <= ? AND not_after > ?",id,previous,fp,now,now).Take(&v).Error;err!=nil{return false,id,ErrStateConflict}
		if err:=transition(s.db.Model(&AgentCredential{}).Where("node_id = ? AND fingerprint = ?",id,previous).Updates(map[string]any{"fingerprint":fp,"certificate":v.Certificate,"not_before":v.NotBefore,"not_after":v.NotAfter,"created_at":v.CreatedAt}));err!=nil{return false,id,err}
		if err:=transition(s.db.Where("node_id = ? AND fingerprint = ?",id,fp).Delete(&StagedAgentRotation{}));err!=nil{return false,id,err}
		err:=s.db.Model(&Node{}).Where("id = ?",id).UpdateColumns(map[string]any{"probe_generation":gorm.Expr("probe_generation + 1"),"last_probe_at":nil,"probe_state":"","health_json":"","probe_latency_ms":0}).Error
		return true,id,err
	})
	return err
}
