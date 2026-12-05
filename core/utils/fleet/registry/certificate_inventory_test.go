package registry

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestCertificateInventoryFiltersAndPaginates(t *testing.T) {
	store, db, csr := setup(t)
	if err := MigrateCredentials(db); err != nil {
		t.Fatal(err)
	}
	now := store.now()
	m := &Management{store: store}
	ctx := context.Background()

	fixtures := []struct {
		state     string
		status    string
		notBefore time.Time
		notAfter  time.Time
	}{
		{state: Approved, status: "expired", notBefore: now.Add(-time.Hour), notAfter: now},
		{state: Approved, status: "expiring", notBefore: now, notAfter: now.Add(certificateExpiryWarningWindow)},
		{state: Approved, status: "valid", notBefore: now, notAfter: now.Add(certificateExpiryWarningWindow + time.Hour)},
		{state: Disabled, status: "missing"},
		{state: Approved, status: "not_yet_valid", notBefore: now.Add(time.Hour), notAfter: now.Add(24 * time.Hour)},
		{state: Pending},
		{state: Revoked, status: "expired", notBefore: now.Add(-time.Hour), notAfter: now},
	}
	for i, fixture := range fixtures {
		id := fmt.Sprintf("a1b2c3d4-e5f6-4789-8abc-%012d", i+1)
		node := Node{ID: id, InvitationID: id, Name: fmt.Sprintf("edge-%d", i+1), State: fixture.state,
			Endpoint: fmt.Sprintf("https://10.0.0.%d:9443", i+1), CSR: csr}
		if err := db.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
		if !fixture.notAfter.IsZero() {
			credential := AgentCredential{NodeID: id, Fingerprint: fmt.Sprintf("%064x", i+1),
				Certificate: []byte("fixture"), NotBefore: fixture.notBefore, NotAfter: fixture.notAfter}
			if err := db.Create(&credential).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	first, err := m.CertificateInventory(ctx, "", "", 2)
	if err != nil || len(first.Items) != 2 || first.Items[0].Status != "expired" ||
		first.Items[1].Status != "expiring" || first.NextAfter != first.Items[1].NodeID ||
		first.Items[1].NotAfter == nil || !first.Items[1].NotAfter.Equal(now.Add(certificateExpiryWarningWindow)) {
		t.Fatalf("unexpected attention page: %+v (%v)", first, err)
	}
	second, err := m.CertificateInventory(ctx, "attention", first.NextAfter, 2)
	if err != nil || len(second.Items) != 2 || second.Items[0].Status != "missing" ||
		second.Items[0].NodeState != Disabled || second.Items[0].NotAfter != nil ||
		second.Items[1].Status != "not_yet_valid" || second.NextAfter != "" {
		t.Fatalf("unexpected next attention page: %+v (%v)", second, err)
	}
	all, err := m.CertificateInventory(ctx, "all", "", 10)
	if err != nil || len(all.Items) != 5 {
		t.Fatalf("unexpected all inventory page: %+v (%v)", all, err)
	}
	valid, err := m.CertificateInventory(ctx, "valid", "", 10)
	if err != nil || len(valid.Items) != 1 || valid.Items[0].Status != "valid" {
		t.Fatalf("unexpected valid inventory page: %+v (%v)", valid, err)
	}
}
