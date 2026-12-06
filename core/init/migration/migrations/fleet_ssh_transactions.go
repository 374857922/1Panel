package migrations

import (
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/go-gormigrate/gormigrate/v2"
)

var AddFleetSSHEnrollmentTransactions = &gormigrate.Migration{
	ID: "20261206-fleet-ssh-enrollment-transactions-v1",
	Migrate: registry.MigrateSSHEnrollmentTransactions,
}
