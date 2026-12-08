package registry

import (
	"context"
	"errors"
	"encoding/hex"
	"net"
	"strconv"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SSHEnrollmentTransaction is an intent/checkpoint record, not a credential
// store. A crash can leave an open record; recovery always requires the original
// host pin, fresh authentication and verification of the original node identity.
type SSHEnrollmentTransaction struct {
	ID string `gorm:"primaryKey;size:36" json:"id"`
	Name string `gorm:"not null;size:64;index" json:"name"`
	Endpoint string `gorm:"not null;size:256;index" json:"endpoint"`
	SSHHost string `gorm:"not null;size:253" json:"sshHost"`
	SSHPort int `gorm:"not null" json:"sshPort"`
	Fingerprint string `gorm:"not null;size:64" json:"fingerprint"`
	Actor string `gorm:"not null;size:128" json:"actor"`
	FleetBinarySHA256 string `gorm:"size:64;not null;default:''" json:"fleetBinarySHA256,omitempty"`
	ReleaseDigest string `gorm:"size:64;not null;default:''" json:"releaseDigest,omitempty"`
	NodeID string `gorm:"size:36;index" json:"nodeId,omitempty"`
	Phase string `gorm:"not null;size:32" json:"phase"`
	State string `gorm:"not null;size:16;index" json:"state"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (SSHEnrollmentTransaction) TableName() string { return "fleet_ssh_enrollment_transactions" }
func MigrateSSHEnrollmentTransactions(db *gorm.DB) error { return db.AutoMigrate(&SSHEnrollmentTransaction{}) }

func (m *Management) BeginSSHEnrollment(ctx context.Context, actor,name,endpoint,host string,port int,fp string)(SSHEnrollmentTransaction,error){
	if !validActor(actor)||!namePattern.MatchString(name)||name=="local"||host==""||len(host)>253||port<1||port>65535||!validSSHPin(net.JoinHostPort(host,strconv.Itoa(port)),fp){return SSHEnrollmentTransaction{},ErrInvalidInput}
	ep,err:=fleet.ParseAgentEndpoint(endpoint)
	if err!=nil||ep.URL()!=endpoint{return SSHEnrollmentTransaction{},ErrInvalidInput}
	return mutate(m,ctx,actor,"ssh.enroll.begin",func(s *Store)(SSHEnrollmentTransaction,string,error){
		var count int64
		if err:=s.db.Model(&SSHEnrollmentTransaction{}).Where("state = ? AND (name = ? OR endpoint = ? OR (ssh_host = ? AND ssh_port = ?))","open",name,endpoint,host,port).Count(&count).Error;err!=nil{return SSHEnrollmentTransaction{},"",err}
		if count!=0{return SSHEnrollmentTransaction{},"",ErrStateConflict}
		now:=s.now().UTC()
		v:=SSHEnrollmentTransaction{ID:uuid.NewString(),Name:name,Endpoint:endpoint,SSHHost:host,SSHPort:port,Fingerprint:fp,Actor:actor,Phase:"prepared",State:"open",CreatedAt:now,UpdatedAt:now}
		err:=s.db.Create(&v).Error
		return v,v.ID,err
	})
}

// RecordSSHRelease pins the exact verified package before remote installation.
func (m *Management) RecordSSHRelease(ctx context.Context, actor, id, digest string) error {
	decoded, err := hex.DecodeString(digest)
	if !validID(id) || err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != digest {
		return ErrInvalidInput
	}
	_, err = mutate(m, ctx, actor, "ssh.enroll.release", func(s *Store) (bool, string, error) {
		query := s.db.Model(&SSHEnrollmentTransaction{}).Where("id = ? AND state = ? AND phase = ? AND release_digest = ?", id, "open", "prepared", "")
		return true, id, transition(query.Updates(map[string]any{"release_digest": digest, "updated_at": s.now().UTC()}))
	})
	return err
}

func (m *Management) SSHEnrollment(ctx context.Context,id string)(SSHEnrollmentTransaction,error){
	var v SSHEnrollmentTransaction
	if !validID(id){return v,ErrInvalidInput}
	err:=m.store.db.WithContext(ctx).Where("id = ?",id).Take(&v).Error
	if errors.Is(err,gorm.ErrRecordNotFound){err=ErrNotFound}
	return v,err
}
func (m *Management) SSHEnrollments(ctx context.Context,limit int)([]SSHEnrollmentTransaction,error){
	if limit<1||limit>100{return nil,ErrInvalidInput}
	v:=make([]SSHEnrollmentTransaction,0)
	err:=m.store.db.WithContext(ctx).Order("created_at DESC, id DESC").Limit(limit).Find(&v).Error
	return v,err
}

func sshPhaseNext(from,to string)bool{
	switch from{
	case "prepared":return to=="native_ready"
	case "native_ready":return to=="csr_ready"
	case "registered":return to=="certificate_ready"
	case "certificate_ready":return to=="pairing_written"
	case "pairing_written":return to=="service_started"
	case "service_started":return to=="confirmed"
	default:return false
	}
}

func (m *Management) AdvanceSSHEnrollment(ctx context.Context,actor,id,from,to string)error{
	if !validID(id)||!sshPhaseNext(from,to){return ErrInvalidInput}
	_,err:=mutate(m,ctx,actor,"ssh.enroll.checkpoint",func(s *Store)(bool,string,error){
		fields:=map[string]any{"phase":to,"updated_at":s.now().UTC()}
		if to=="confirmed"{fields["state"]="confirmed"}
		e:=transition(s.db.Model(&SSHEnrollmentTransaction{}).Where("id = ? AND state = ? AND phase = ?",id,"open",from).Updates(fields))
		return true,id,e
	})
	return err
}

// Consume and bind the node UUID in the same transaction. If the checkpoint
// or its audit fails, neither token consumption nor registration is committed.
func (m *Management) ConsumeSSHEnrollment(ctx context.Context,actor,id,token string,csr []byte)(Node,error){
	if !validID(id){return Node{},ErrInvalidInput}
	return mutate(m,ctx,actor,"ssh.enroll.register",func(s *Store)(Node,string,error){
		if e:=transition(s.db.Model(&SSHEnrollmentTransaction{}).Where("id = ? AND state = ? AND phase = ?",id,"open","csr_ready").Update("updated_at",s.now().UTC()));e!=nil{return Node{},id,e}
		var v SSHEnrollmentTransaction
		if e:=s.db.Where("id = ?",id).Take(&v).Error;e!=nil{return Node{},id,e}
		n,e:=s.Consume(ctx,token,csr)
		if e!=nil{return Node{},id,e}
		if n.Name!=v.Name||n.Endpoint!=v.Endpoint{return Node{},id,ErrStateConflict}
		e=transition(s.db.Model(&SSHEnrollmentTransaction{}).Where("id = ? AND state = ? AND phase = ?",id,"open","csr_ready").Updates(map[string]any{"node_id":n.ID,"phase":"registered","updated_at":s.now().UTC()}))
		return n,id,e
	})
}

// Only pre-registration transactions can be abandoned. This does not undo
// remote files or services and does not silently retry uncertain writes.
func (m *Management) AbandonSSHEnrollment(ctx context.Context,actor,id string)error{
	if !validID(id){return ErrInvalidInput}
	_,err:=mutate(m,ctx,actor,"ssh.enroll.abandon",func(s *Store)(bool,string,error){
		e:=transition(s.db.Model(&SSHEnrollmentTransaction{}).Where("id = ? AND state = ? AND node_id = ? AND fleet_binary_sha256 = ?",id,"open","","").Updates(map[string]any{"state":"abandoned","updated_at":s.now().UTC()}))
		return true,id,e
	})
	return err
}

// RecordSSHBinaryIntent persists the exact artifact hash BEFORE publication.
// Only the initial pre-registration transaction may acquire an artifact.
func(m *Management) RecordSSHBinaryIntent(ctx context.Context,actor,id,hash string)error{
	b,e:=hex.DecodeString(hash)
	if !validID(id)||e!=nil||len(b)!=32||hex.EncodeToString(b)!=hash{return ErrInvalidInput}
	_,err:=mutate(m,ctx,actor,"ssh.enroll.artifact",func(s *Store)(bool,string,error){
		e:=transition(s.db.Model(&SSHEnrollmentTransaction{}).Where("id = ? AND state = ? AND node_id = ? AND phase = ? AND fleet_binary_sha256 = ?",id,"open","","prepared","").Updates(map[string]any{"fleet_binary_sha256":hash,"updated_at":s.now().UTC()}))
		return true,id,e
	})
	return err
}
func(m *Management) ClearSSHBinaryIntent(ctx context.Context,actor,id,hash string)error{
	if !validID(id)||len(hash)!=64{return ErrInvalidInput}
	_,err:=mutate(m,ctx,actor,"ssh.enroll.compensate",func(s *Store)(bool,string,error){
		e:=transition(s.db.Model(&SSHEnrollmentTransaction{}).Where("id = ? AND state = ? AND node_id = ? AND fleet_binary_sha256 = ?",id,"open","",hash).Updates(map[string]any{"fleet_binary_sha256":"","updated_at":s.now().UTC()}))
		return true,id,e
	})
	return err
}
