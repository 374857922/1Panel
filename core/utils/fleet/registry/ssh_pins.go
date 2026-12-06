package registry

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SSHHostPin struct {
	Address string `gorm:"primaryKey;size:270"`
	Fingerprint string `gorm:"not null;size:64"`
	ConfirmedBy string `gorm:"not null;size:128"`
	CreatedAt time.Time
}

func (SSHHostPin) TableName() string { return "fleet_ssh_host_pins" }
func MigrateSSHHostPins(db *gorm.DB) error { return db.AutoMigrate(&SSHHostPin{}) }

func validSSHPin(addr, fp string) bool {
	if addr=="" || len(addr)>270 || strings.ContainsAny(addr,"\r\n\x00") || !strings.HasPrefix(fp,"SHA256:") { return false }
	encoded:=strings.TrimPrefix(fp,"SHA256:")
	b,e:=base64.RawStdEncoding.Strict().DecodeString(encoded)
	return e==nil && len(b)==32 && base64.RawStdEncoding.EncodeToString(b)==encoded
}

func (m *Management) CheckSSHPin(ctx context.Context, addr, fp string) error {
	if !validSSHPin(addr,fp) { return ErrInvalidInput }
	var pin SSHHostPin
	e:=m.store.db.WithContext(ctx).Where("address = ?",addr).Take(&pin).Error
	if errors.Is(e,gorm.ErrRecordNotFound) { return nil }
	if e!=nil { return e }
	if pin.Fingerprint!=fp { return ErrStateConflict }
	return nil
}

func (m *Management) PinSSHHost(ctx context.Context, addr, fp, actor string) error {
	if !validSSHPin(addr,fp) || !validActor(actor) { return ErrInvalidInput }
	return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p:=SSHHostPin{Address:addr,Fingerprint:fp,ConfirmedBy:actor,CreatedAt:m.store.now().UTC()}
		if e:=tx.Clauses(clause.OnConflict{DoNothing:true}).Create(&p).Error;e!=nil{return e}
		var stored SSHHostPin
		if e:=tx.Where("address = ?",addr).Take(&stored).Error;e!=nil{return e}
		if stored.Fingerprint!=fp{return ErrStateConflict}
		return nil
	})
}

func (m *Management) CheckSSHEnrollmentTarget(ctx context.Context,name,endpoint string)error{
	if !namePattern.MatchString(name)||name=="local"{return ErrInvalidInput}
	target,err:=fleet.ParseAgentEndpoint(endpoint)
	if err!=nil||target.URL()!=endpoint{return ErrInvalidInput}
	var count int64
	if err=m.store.db.WithContext(ctx).Model(&Node{}).Where("name = ? OR endpoint = ?",name,endpoint).Count(&count).Error;err!=nil{return err}
	if count!=0{return ErrStateConflict}
	return nil
}
