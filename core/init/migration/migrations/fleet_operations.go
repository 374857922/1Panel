package migrations

import (
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/go-gormigrate/gormigrate/v2"
)
var AddFleetOperations=&gormigrate.Migration{ID:"20261205-fleet-operations-v1",Migrate:registry.MigrateOperations}
