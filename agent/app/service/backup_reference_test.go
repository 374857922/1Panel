package service

import (
	"path/filepath"
	"testing"

	"github.com/1Panel-dev/1Panel/agent/app/model"
	"github.com/1Panel-dev/1Panel/agent/global"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestBackupReferenceCheckPropagatesQueryFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "backup.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousDB := global.DB
	global.DB = db
	t.Cleanup(func() {
		global.DB = previousDB
		_ = sqlDB.Close()
	})

	const name = "public-backup"
	service := BackupService{}
	if err := service.CheckUsed(name, true); err == nil {
		t.Fatal("missing backup table was treated as an unused account")
	}
	if err := db.AutoMigrate(&model.BackupAccount{}); err != nil {
		t.Fatal(err)
	}
	if err := service.CheckUsed(name, true); err != nil {
		t.Fatalf("an absent account should be safe: %v", err)
	}
	if err := db.Create(&model.BackupAccount{Name: name, IsPublic: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.CheckUsed(name, true); err == nil {
		t.Fatal("missing cronjob table was treated as an unused account")
	}
	if err := db.AutoMigrate(&model.Cronjob{}); err != nil {
		t.Fatal(err)
	}
	if err := service.CheckUsed(name, true); err != nil {
		t.Fatalf("an unused account should be safe: %v", err)
	}
}
