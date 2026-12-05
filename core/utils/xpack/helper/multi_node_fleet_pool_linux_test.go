//go:build linux && !xpack && !enterprise

package helper

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestFleetProxyPoolReusesCredentialsAndInvalidatesOnLifecycleChange(t *testing.T) {
	ctx := context.Background()
	const cp = "a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	const actor = "admin"
	const name = "edge"

	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("1PANEL_FLEET_CONTROL_PLANE_ID", cp)
	t.Setenv("1PANEL_FLEET_CA_DIR", dir)
	ca, err := fleet.NewCertificateAuthority(cp, time.Now().UTC().Truncate(time.Second), 365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := fleet.SaveNewCA(dir, ca); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fleet.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	for _, migrate := range []func(*gorm.DB) error{registry.Migrate, registry.MigrateManagement, registry.MigrateCredentials} {
		if err := migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	store := registry.NewManagement(db)
	invite, err := store.Issue(ctx, actor, name, "https://10.0.0.2:9443", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, csr, err := fleet.GenerateAgentKeyAndCSR()
	if err != nil {
		t.Fatal(err)
	}
	node, err := store.Consume(ctx, actor, invite.Token, csr)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(ctx, actor, node.ID, node.CSRFingerprint); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IssueCertificate(ctx, actor, node.ID, cp, ca, time.Hour); err != nil {
		t.Fatal(err)
	}

	pool := fleetProxyPool{entries: make(map[string]fleetProxyEntry)}
	first, proxyErr := pool.client(ctx, db, name)
	if proxyErr != nil {
		t.Fatalf("first build: %+v", proxyErr)
	}
	defer pool.evict(name)

	caPath := filepath.Join(dir, "ca.pem")
	if err := os.Rename(caPath, caPath+".saved"); err != nil {
		t.Fatal(err)
	}
	cached, proxyErr := pool.client(ctx, db, name)
	if proxyErr != nil || cached.client != first.client {
		t.Fatalf("expected cached transport with CA file unavailable: %+v", proxyErr)
	}
	// Both transitions happen between requests. The generation still changes,
	// so the previous transport cannot be returned when the node is enabled again.
	for _, enabled := range []bool{false, true} {
		if err := store.SetEnabled(ctx, actor, node.ID, enabled); err != nil {
			t.Fatal(err)
		}
	}
	if client, proxyErr := pool.client(ctx, db, name); client.client != nil || proxyErr == nil {
		t.Fatal("cached transport survived a lifecycle change")
	}
	if err := os.Rename(caPath+".saved", caPath); err != nil {
		t.Fatal(err)
	}
	fresh, proxyErr := pool.client(ctx, db, name)
	if proxyErr != nil || fresh.client == first.client {
		t.Fatalf("expected a fresh transport: %+v", proxyErr)
	}
	if err := store.SetEnabled(ctx, actor, node.ID, false); err != nil {
		t.Fatal(err)
	}
	if client, proxyErr := pool.client(ctx, db, name); client.client != nil || proxyErr == nil {
		t.Fatal("disabled node retained access")
	}
}
