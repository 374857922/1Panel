package migrations
import(
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/go-gormigrate/gormigrate/v2"
)
var AddFleetTaskGraph=&gormigrate.Migration{ID:"20261206-fleet-task-graph-v1",Migrate:registry.MigrateTaskScheduler}
