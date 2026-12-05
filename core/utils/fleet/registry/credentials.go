package registry

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
)

// AgentCredential contains only public certificate material. Only the active
// credential is pinned for a node.
type AgentCredential struct {
	NodeID string `gorm:"primaryKey;size:36" json:"nodeId"`
	Fingerprint string `gorm:"not null;uniqueIndex;size:64" json:"fingerprint"`
	Certificate []byte `gorm:"not null" json:"-"`
	NotBefore time.Time `gorm:"not null" json:"notBefore"`
	NotAfter time.Time `gorm:"not null" json:"notAfter"`
	CreatedAt time.Time `json:"createdAt"`
}

func (AgentCredential) TableName() string { return "fleet_agent_credentials" }

func MigrateCredentials(db *gorm.DB) error { return db.AutoMigrate(&AgentCredential{}) }

// IssueAgentCredential issues the first Agent certificate only for an approved
// node and pins its DER fingerprint in the same database transaction. No
// Agent private key or Core client key is persisted here. Never expose this
// internal method without administrator authentication and audit.
func (s *Store) IssueAgentCredential(ctx context.Context, id, controlPlaneID string, ca *fleet.CertificateAuthority, ttl time.Duration) ([]byte,error){
	return s.issueAgentCredential(ctx, id, controlPlaneID, ca, ttl, "")
}

func (s *Store) issueAgentCredential(ctx context.Context, id, controlPlaneID string, ca *fleet.CertificateAuthority, ttl time.Duration, previous string) ([]byte,error) {
	if !validID(id)||!validID(controlPlaneID)||ca==nil{return nil,ErrInvalidInput}
	now:=s.now().UTC().Truncate(time.Second)
	var cert []byte
	err:=s.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		// Acquire the SQLite write transaction before loading mutable state.
		if err:=transition(tx.Model(&Node{}).Where("id = ? AND state = ?",id,Approved).Update("updated_at",now));err!=nil{return err}
		var node Node
		if err:=tx.Where("id = ?",id).Take(&node).Error;err!=nil{return err}
		var prior AgentCredential
		err:=tx.Where("node_id = ?",id).Take(&prior).Error
		switch {
		case err == nil && (previous == "" || prior.Fingerprint != previous):
			return ErrStateConflict
		case errors.Is(err, gorm.ErrRecordNotFound) && previous != "":
			return ErrStateConflict
		case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
			return err
		}
		canonical,fp,err:=fleet.ValidateEnrollmentCSR(node.CSR)
		if err!=nil||fp!=node.CSRFingerprint{return ErrStateConflict}
		target,err:=fleet.ParseAgentEndpoint(node.Endpoint)
		if err!=nil||target.URL()!=node.Endpoint{return ErrInvalidInput}
		cert,err=ca.IssueAgentCertificate(canonical,controlPlaneID,id,target.Address(),now,ttl)
		if err!=nil{return err}
		if err=fleet.VerifyAgentCertificate(cert,ca.CertificatePEM(),controlPlaneID,id,target.Address(),now);err!=nil{return err}
		block,_:=pem.Decode(cert)
		if block==nil{return fleet.ErrInvalidCertificate}
		leaf,err:=x509.ParseCertificate(block.Bytes)
		if err!=nil{return err}
		sum:=sha256.Sum256(leaf.Raw)
		credential := AgentCredential{NodeID:id,Fingerprint:hex.EncodeToString(sum[:]),Certificate:cert,NotBefore:leaf.NotBefore,NotAfter:leaf.NotAfter,CreatedAt:now}
		if previous == "" {
			return tx.Create(&credential).Error
		}
		if !credential.NotBefore.After(prior.NotBefore) {
			return ErrStateConflict
		}
		if err := transition(tx.Model(&AgentCredential{}).Where("node_id = ? AND fingerprint = ?", id, previous).Updates(credential)); err != nil {
			return err
		}
		return tx.Model(&Node{}).Where("id = ?", id).UpdateColumns(map[string]any{
			"probe_generation": gorm.Expr("probe_generation + 1"),
			"last_probe_at": nil, "probe_state": "", "health_json": "", "probe_latency_ms": 0,
		}).Error
	})
	if err!=nil{return nil,err}
	return cert,nil
}

// AuthorizeAgentPeer is the Core-side TLS authorization callback. The
// certificate chain, endpoint and node URI are checked by the transport.
// This query also denies revoked nodes, absent pins and expired credentials.
func (s *Store) AuthorizeAgentPeer(ctx context.Context,id,fingerprint string)error{
	if !validID(id)||len(fingerprint)!=64{return fleet.ErrPeerDenied}
	if _,err:=hex.DecodeString(fingerprint);err!=nil{return fleet.ErrPeerDenied}
	now:=s.now().UTC()
	var count int64
	err:=s.db.WithContext(ctx).Table("fleet_agent_credentials AS c").
		Joins("JOIN fleet_nodes AS n ON n.id = c.node_id").
		Where("n.id = ? AND n.state = ? AND c.fingerprint = ? AND c.not_before <= ? AND c.not_after > ?",id,Approved,fingerprint,now,now).
		Count(&count).Error
	if err!=nil||count!=1{return fleet.ErrPeerDenied}
	return nil
}
