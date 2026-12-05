package registry

import (
	"context"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	ErrInvalidInput = errors.New("invalid Fleet registry input")
	ErrInvitationUnavailable = errors.New("Fleet invitation unavailable")
	ErrStateConflict = errors.New("Fleet state conflict")
	ErrNotFound = errors.New("Fleet record not found")
)

var namePattern = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$|^[a-z0-9]$")

const maxInvitationTTL = 15 * time.Minute

type Store struct {
	db *gorm.DB
	now func() time.Time
}

func New(db *gorm.DB) *Store {
	// SQL logging must not expose invitation digests or user-supplied CSR data.
	// Structured, redacted operation audit belongs at the service boundary.
	return &Store{db: db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}), now: time.Now}
}

type IssuedInvitation struct {
	Invitation Invitation `json:"invitation"`
	Token string `json:"token"`
}

func validActor(actor string) bool {
	return actor != "" && len(actor) <= 128 && strings.TrimSpace(actor) == actor && !strings.ContainsAny(actor, "\r\n\x00")
}

// Issue binds a short-lived invitation to an operator-selected name and endpoint.
// Only the digest is persisted. The caller must protect the one-time response.
func (s *Store) Issue(ctx context.Context, name, endpoint, actor string, ttl time.Duration) (IssuedInvitation, error) {
	if !namePattern.MatchString(name) || name == "local" || !validActor(actor) || ttl < time.Minute || ttl > maxInvitationTTL {
		return IssuedInvitation{}, ErrInvalidInput
	}
	target, err := fleet.ParseAgentEndpoint(endpoint)
	if err != nil { return IssuedInvitation{}, ErrInvalidInput }
	token, err := fleet.GenerateEnrollmentToken()
	if err != nil { return IssuedInvitation{}, err }
	digest, err := fleet.HashEnrollmentToken(token)
	if err != nil { return IssuedInvitation{}, err }
	now := s.now().UTC()
	inv := Invitation{ID: uuid.NewString(), TokenHash: hex.EncodeToString(digest[:]), Name: name, Endpoint: target.URL(), CreatedBy: actor, CreatedAt: now, ExpiresAt: now.Add(ttl)}
	if err := s.db.WithContext(ctx).Create(&inv).Error; err != nil {
		return IssuedInvitation{}, err
	}
	inv.TokenHash = ""
	return IssuedInvitation{Invitation: inv, Token: token}, nil
}

// Consume uses an atomic conditional write before any reads in the transaction.
// A duplicate node or any later failure rolls back token consumption as well.
// The endpoint and name are taken only from the invitation, never the caller.
func (s *Store) Consume(ctx context.Context, token string, csr []byte) (Node, error) {
	digest, err := fleet.HashEnrollmentToken(token)
	if err != nil { return Node{}, ErrInvitationUnavailable }
	canonical, fingerprint, err := fleet.ValidateEnrollmentCSR(csr)
	if err != nil { return Node{}, ErrInvalidInput }
	hash := hex.EncodeToString(digest[:])
	now := s.now().UTC()
	var node Node
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Invitation{}).
			Where("token_hash = ? AND consumed_at IS NULL AND revoked_at IS NULL AND expires_at > ?", hash, now).
			Update("consumed_at", now)
		if result.Error != nil { return result.Error }
		if result.RowsAffected != 1 { return ErrInvitationUnavailable }
		var inv Invitation
		if err := tx.Where("token_hash = ?", hash).Take(&inv).Error; err != nil { return err }
		endpoint, err := fleet.ParseAgentEndpoint(inv.Endpoint)
		if err != nil || endpoint.URL() != inv.Endpoint || !namePattern.MatchString(inv.Name) || inv.Name == "local" {
			return ErrInvalidInput
		}
		node = Node{ID: uuid.NewString(), InvitationID: inv.ID, Name: inv.Name, Endpoint: inv.Endpoint, State: Pending, CSR: canonical, CSRFingerprint: fingerprint, CreatedAt: now, UpdatedAt: now}
		return tx.Create(&node).Error
	})
	if err != nil { return Node{}, err }
	node.CSR = nil
	return node, nil
}

// Approve records human review of the exact CSR fingerprint. It does not issue
// a certificate, start a listener, or grant access to an Agent.
func (s *Store) Approve(ctx context.Context, id, fingerprint, actor string) error {
	if !validActor(actor) || len(fingerprint) != 64 || !validID(id) { return ErrInvalidInput }
	if _, err := hex.DecodeString(fingerprint); err != nil { return ErrInvalidInput }
	now := s.now().UTC()
	return transition(s.db.WithContext(ctx).Model(&Node{}).
		Where("id = ? AND state = ? AND csr_fingerprint = ?", id, Pending, fingerprint).
		Updates(map[string]any{"state": Approved, "approved_by": actor, "approved_at": now, "updated_at": now}))
}

// Revoke is terminal for this registry record. Certificate revocation and
// live transport teardown must also be enforced when transport is implemented.
func (s *Store) Revoke(ctx context.Context, id, actor string) error {
	if !validID(id) || !validActor(actor) { return ErrInvalidInput }
	now := s.now().UTC()
	return transition(s.db.WithContext(ctx).Model(&Node{}).
		Where("id = ? AND state IN ?", id, []string{Pending, Approved, Disabled}).
		Updates(map[string]any{"state": Revoked, "revoked_by": actor, "revoked_at": now, "updated_at": now, "probe_generation":gorm.Expr("probe_generation + 1"),"last_probe_at":nil,"probe_state":"","health_json":"","probe_latency_ms":0}))
}

func (s *Store) RevokeInvitation(ctx context.Context, id string) error {
	if !validID(id) { return ErrInvalidInput }
	return transition(s.db.WithContext(ctx).Model(&Invitation{}).
		Where("id = ? AND consumed_at IS NULL AND revoked_at IS NULL", id).
		Update("revoked_at", s.now().UTC()))
}

func transition(r *gorm.DB) error {
	if r.Error != nil { return r.Error }
	if r.RowsAffected != 1 { return ErrStateConflict }
	return nil
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && u.String() == id
}

func (s *Store) Get(ctx context.Context, id string) (Node, error) {
	if !validID(id) { return Node{}, ErrInvalidInput }
	var node Node
	err := s.db.WithContext(ctx).Omit("csr").Where("id = ?", id).Take(&node).Error
	if errors.Is(err, gorm.ErrRecordNotFound) { return Node{}, ErrNotFound }
	if err != nil { return Node{}, err }
	return node, nil
}

// List uses a bounded, stable ID cursor; it does not return CSR material.
func (s *Store) List(ctx context.Context, after string, limit int) ([]Node, error) {
	if limit < 1 || limit > 100 || (after != "" && !validID(after)) { return nil, ErrInvalidInput }
	nodes := make([]Node, 0)
	q := s.db.WithContext(ctx).Model(&Node{}).Omit("csr").Order("id ASC").Limit(limit)
	if after != "" { q = q.Where("id > ?", after) }
	err := q.Find(&nodes).Error
	return nodes, err
}
