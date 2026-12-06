package migrations

import (
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/go-gormigrate/gormigrate/v2"
)

var AddFleetSSHBinaryReceipts = &gormigrate.Migration{
	ID:"20261206-fleet-ssh-binary-receipts-v1",
	Migrate:registry.MigrateSSHEnrollmentTransactions,
}
