package registry

import (
	"context"
	"time"
)

const certificateExpiryWarningWindow = 30 * 24 * time.Hour

type CertificateInventoryItem struct {
	NodeID      string     `json:"nodeId"`
	Name        string     `json:"name"`
	DisplayName string     `json:"displayName"`
	Endpoint    string     `json:"endpoint"`
	NodeState   string     `json:"nodeState"`
	Status      string     `json:"status"`
	NotAfter    *time.Time `json:"notAfter,omitempty"`
}

type CertificateInventoryPage struct {
	Items     []CertificateInventoryItem `json:"items"`
	NextAfter string                     `json:"nextAfter,omitempty"`
}

// CertificateInventory reports the recorded leaf lifetime. It does not load
// key material or contact nodes, so expiry remains visible when they are offline.
func (m *Management) CertificateInventory(ctx context.Context, status, after string, limit int) (CertificateInventoryPage, error) {
	var page CertificateInventoryPage
	if limit < 1 || limit > 100 || (after != "" && !validID(after)) {
		return page, ErrInvalidInput
	}

	now := m.store.now().UTC()
	inventory := m.store.db.WithContext(ctx).Table("fleet_nodes AS n").
		Select(`n.id AS node_id, n.name, n.display_name, n.endpoint, n.state AS node_state, c.not_after,
			CASE
				WHEN c.node_id IS NULL THEN 'missing'
				WHEN c.not_after <= ? THEN 'expired'
				WHEN c.not_before > ? THEN 'not_yet_valid'
				WHEN c.not_after <= ? THEN 'expiring'
				ELSE 'valid'
			END AS status`, now, now, now.Add(certificateExpiryWarningWindow)).
		Joins("LEFT JOIN fleet_agent_credentials AS c ON c.node_id = n.id").
		Where("n.state IN ?", []string{Approved, Disabled})
	if after != "" {
		inventory = inventory.Where("n.id > ?", after)
	}
	query := m.store.db.WithContext(ctx).Table("(?) AS inventory", inventory)
	switch status {
	case "all":
	case "", "attention":
		query = query.Where("status <> ?", "valid")
	case "missing", "expired", "not_yet_valid", "expiring", "valid":
		query = query.Where("status = ?", status)
	default:
		return page, ErrInvalidInput
	}
	page.Items = make([]CertificateInventoryItem, 0, limit+1)
	if err := query.Order("node_id ASC").Limit(limit + 1).Find(&page.Items).Error; err != nil {
		return CertificateInventoryPage{}, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.NextAfter = page.Items[limit-1].NodeID
	}
	return page, nil
}
