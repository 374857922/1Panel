package registry

import "context"

// NativeProxyTarget is the live routing and certificate pin for native requests.
type NativeProxyTarget struct {
	ID              string
	Endpoint        string
	ProbeGeneration uint64
	Fingerprint     string
}

// GetNativeProxyTarget checks state and certificate validity in one query.
// The public certificate is loaded separately when a transport is built.
func (m *Management) GetNativeProxyTarget(ctx context.Context, name string) (NativeProxyTarget, error) {
	if !namePattern.MatchString(name) || name == "local" {
		return NativeProxyTarget{}, ErrInvalidInput
	}
	now := m.store.now().UTC()
	var target NativeProxyTarget
	err := m.store.db.WithContext(ctx).Table("fleet_nodes AS n").
		Select("n.id, n.endpoint, n.probe_generation, COALESCE(c.fingerprint, '') AS fingerprint").
		Joins("LEFT JOIN fleet_agent_credentials AS c ON c.node_id = n.id AND c.not_before <= ? AND c.not_after > ?", now, now).
		Where("n.name = ? AND n.state = ?", name, Approved).
		Take(&target).Error
	return target, err
}


// CheckNativeProxyIdentity binds a browser request to the exact enrollment.
// Legacy name-only callers are safe only while the name has never been reused.
// Consumed invitations survive DeleteRevoked, unlike the current node record.
func (m *Management) CheckNativeProxyIdentity(ctx context.Context, name string, target NativeProxyTarget, expectedID string) error {
	if !validID(target.ID) || !namePattern.MatchString(name) || name == "local" {
		return ErrInvalidInput
	}
	if expectedID != "" {
		if !validID(expectedID) || expectedID != target.ID {
			return ErrStateConflict
		}
		return nil
	}
	var count int64
	err := m.store.db.WithContext(ctx).Model(&Invitation{}).
		Where("name = ? AND consumed_at IS NOT NULL", name).Count(&count).Error
	if err != nil { return err }
	if count != 1 { return ErrStateConflict }
	return nil
}
