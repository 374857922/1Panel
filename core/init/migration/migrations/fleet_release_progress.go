package migrations
import(
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/go-gormigrate/gormigrate/v2"
)
var AddFleetReleaseProgress=&gormigrate.Migration{ID:"20261207-fleet-release-progress-v1",Migrate:registry.MigrateTaskScheduler}
