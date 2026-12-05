package migrations

import (
	"github.com/1Panel-dev/1Panel/core/app/dto"
	"github.com/1Panel-dev/1Panel/core/init/migration/helper"
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)
var AddFleetMenu=&gormigrate.Migration{ID:"20261205-fleet-menu-v1",Migrate:func(tx *gorm.DB)error{
	return helper.UpsertChildMenuByLabel(tx,"System-Menu",dto.ShowMenu{ID: "7901", Disabled: false, Title: "menu.fleet", IsShow: true, Label: "FleetManagement", Path: "/hosts/fleet", Sort: 90},"")
}}
