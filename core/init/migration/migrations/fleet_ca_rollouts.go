package migrations
import (
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/go-gormigrate/gormigrate/v2"
)
var AddFleetCARollouts=&gormigrate.Migration{ID:"20261206-fleet-ca-rollouts-v1",Migrate:registry.MigrateCARollouts}
