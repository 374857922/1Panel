// Package registry implements the internal Fleet enrollment persistence layer.
// It is not an HTTP authentication boundary or a remote-access grant.
package registry

import (
	"time"

	"gorm.io/gorm"
)

const (
	Pending  = "pending"
	Approved = "approved"
	Disabled = "disabled"
	Revoked  = "revoked"
)

type Invitation struct {
	ID         string     `gorm:"primaryKey;size:36" json:"id"`
	TokenHash  string     `gorm:"not null;uniqueIndex;size:64" json:"-"`
	Name       string     `gorm:"not null;size:64" json:"name"`
	Endpoint   string     `gorm:"not null;size:256" json:"endpoint"`
	CreatedBy  string     `gorm:"not null;size:128" json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `gorm:"not null;index" json:"expiresAt"`
	ConsumedAt *time.Time `json:"consumedAt"`
	RevokedAt  *time.Time `json:"revokedAt"`
}

func (Invitation) TableName() string { return "fleet_enrollment_invitations" }

type Node struct {
	ID             string     `gorm:"primaryKey;size:36" json:"id"`
	InvitationID   string     `gorm:"not null;uniqueIndex;size:36" json:"invitationId"`
	Name           string     `gorm:"not null;uniqueIndex;size:64" json:"name"`
	Endpoint       string     `gorm:"not null;uniqueIndex;size:256" json:"endpoint"`
	DisplayName    string     `gorm:"size:128" json:"displayName"`
	Group          string     `gorm:"column:node_group;size:64;index" json:"group"`
	Remark         string     `gorm:"size:512" json:"remark"`
	ProbeGeneration uint64 `gorm:"not null;default:0" json:"-"`
	LastProbeAt *time.Time `json:"lastProbeAt"`
	LastSeenAt *time.Time `json:"lastSeenAt"`
	ProbeState string `gorm:"size:24" json:"probeState"`
	ProbeLatencyMs int64 `json:"probeLatencyMs"`
	HealthJSON string `json:"-"`
	Connectivity string `gorm:"-" json:"connectivity"`
	State          string     `gorm:"not null;index;size:16" json:"state"`
	CSR            []byte     `gorm:"not null" json:"-"`
	CSRFingerprint string     `gorm:"not null;size:64" json:"csrFingerprint"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	ApprovedBy     string     `gorm:"size:128" json:"approvedBy,omitempty"`
	ApprovedAt     *time.Time `json:"approvedAt,omitempty"`
	RevokedBy      string     `gorm:"size:128" json:"revokedBy,omitempty"`
	RevokedAt      *time.Time `json:"revokedAt,omitempty"`
}

// Approved means human-reviewed, not connected or authorized for remote traffic.
func (Node) TableName() string { return "fleet_nodes" }

func Migrate(db *gorm.DB) error {
	return db.AutoMigrate(&Invitation{}, &Node{})
}
