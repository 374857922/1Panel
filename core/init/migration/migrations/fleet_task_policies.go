package migrations
import(
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/go-gormigrate/gormigrate/v2"
)
var AddFleetTaskPolicies=&gormigrate.Migration{ID:"20261206-fleet-task-policies-v1",Migrate:registry.MigrateTaskPolicies}
