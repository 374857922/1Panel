package registry

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
)

// AuditEvent contains only identifiers and action metadata. Never persist
// invitation tokens, CSR contents, private keys, or request bodies here.
type AuditEvent struct {
	ID uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	Actor string `gorm:"not null;size:128" json:"actor"`
	Action string `gorm:"not null;size:32" json:"action"`
	TargetID string `gorm:"not null;size:36;index" json:"targetId"`
	ResourceType string `gorm:"size:32" json:"resourceType,omitempty"`
	ResourceID string `gorm:"size:128" json:"resourceId,omitempty"`
	OperationID string `gorm:"size:36;index" json:"operationId,omitempty"`
	Outcome string `gorm:"size:16" json:"outcome,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}
func (AuditEvent) TableName() string {return "fleet_audit_events"}

func MigrateManagement(db *gorm.DB) error {
	return db.AutoMigrate(&Node{}, &AuditEvent{})
}

type Management struct {store *Store}
func NewManagement(db *gorm.DB) *Management {return &Management{store:New(db)}}

// Successful mutations and their redacted audit record commit together.
// Store methods are reused inside the same transaction; nested transactions
// use GORM savepoints. A failed audit insert rolls back the mutation.
func mutate[T any](m *Management,ctx context.Context,actor,action string,fn func(*Store)(T,string,error))(T,error){
	var zero T
	if !validActor(actor){return zero,ErrInvalidInput}
	var value T
	err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
		s:=&Store{db:tx,now:m.store.now}
		result,target,err:=fn(s)
		if err!=nil{return err}
		if err:=tx.Create(&AuditEvent{Actor:actor,Action:action,TargetID:target,CreatedAt:s.now().UTC()}).Error;err!=nil{return err}
		value=result
		return nil
	})
	if err!=nil{return zero,err}
	return value,nil
}

func (m *Management) Issue(ctx context.Context,actor,name,endpoint string,ttl time.Duration)(IssuedInvitation,error){
	return mutate(m,ctx,actor,"invitation.issue",func(s *Store)(IssuedInvitation,string,error){
		i,e:=s.Issue(ctx,name,endpoint,actor,ttl);return i,i.Invitation.ID,e
	})
}

func (m *Management) Consume(ctx context.Context,actor,token string,csr []byte)(Node,error){
	return mutate(m,ctx,actor,"node.register",func(s *Store)(Node,string,error){
		n,e:=s.Consume(ctx,token,csr);return n,n.ID,e
	})
}

func (m *Management) Approve(ctx context.Context,actor,id,fingerprint string)error{
	_,err:=mutate(m,ctx,actor,"node.approve",func(s *Store)(bool,string,error){return true,id,s.Approve(ctx,id,fingerprint,actor)})
	return err
}

func (m *Management) Revoke(ctx context.Context,actor,id string)error{
	_,err:=mutate(m,ctx,actor,"node.revoke",func(s *Store)(bool,string,error){return true,id,s.Revoke(ctx,id,actor)})
	return err
}

func (m *Management) RevokeInvitation(ctx context.Context,actor,id string)error{
	_,err:=mutate(m,ctx,actor,"invitation.revoke",func(s *Store)(bool,string,error){return true,id,s.RevokeInvitation(ctx,id)})
	return err
}

// SetEnabled is reversible only between approved and disabled. A disabled
// node is denied by AuthorizeAgentPeer; revoked nodes cannot be re-enabled.
func (m *Management) SetEnabled(ctx context.Context,actor,id string,enabled bool)error{
	if !validID(id){return ErrInvalidInput}
	from,to,action:=Approved,Disabled,"node.disable"
	if enabled{from,to,action=Disabled,Approved,"node.enable"}
	_,err:=mutate(m,ctx,actor,action,func(s *Store)(bool,string,error){
		e:=transition(s.db.WithContext(ctx).Model(&Node{}).Where("id = ? AND state = ?",id,from).
			Updates(map[string]any{"state":to,"updated_at":s.now().UTC(),"probe_generation":gorm.Expr("probe_generation + 1"),"last_probe_at":nil,"probe_state":"","health_json":"","probe_latency_ms":0}))
		return true,id,e
	})
	return err
}

type Metadata struct {
	DisplayName string `json:"displayName"`
	Group string `json:"group"`
	Remark string `json:"remark"`
}
func validText(v string,max int)bool{
	return len(v)<=max && utf8.ValidString(v) && strings.TrimSpace(v)==v && strings.IndexFunc(v,unicode.IsControl)<0
}

// Metadata changes never modify the enrollment name, endpoint or identity.
func (m *Management) UpdateMetadata(ctx context.Context,actor,id string,v Metadata)error{
	if !validID(id)||!validText(v.DisplayName,128)||!validText(v.Group,64)||!validText(v.Remark,512){return ErrInvalidInput}
	_,err:=mutate(m,ctx,actor,"node.metadata",func(s *Store)(bool,string,error){
		e:=transition(s.db.WithContext(ctx).Model(&Node{}).Where("id = ? AND state IN ?",id,[]string{Pending,Approved,Disabled}).
			Updates(map[string]any{"display_name":v.DisplayName,"node_group":v.Group,"remark":v.Remark,"updated_at":s.now().UTC()}))
		return true,id,e
	})
	return err
}

// DeleteRevoked removes only a terminally revoked record and its public
// credential. The consumed invitation and audit history remain. Re-enrollment
// of the same name/IP requires a new invitation, node ID and certificate.
func (m *Management) DeleteRevoked(ctx context.Context,actor,id string)error{
	if !validID(id){return ErrInvalidInput}
	_,err:=mutate(m,ctx,actor,"node.delete",func(s *Store)(bool,string,error){
		if e:=transition(s.db.WithContext(ctx).Where("id = ? AND state = ?",id,Revoked).Delete(&Node{}));e!=nil{return false,id,e}
		e:=s.db.WithContext(ctx).Where("node_id = ?",id).Delete(&AgentCredential{}).Error
		return true,id,e
	})
	return err
}

func (m *Management) Get(ctx context.Context,id string)(Node,error){n,e:=m.store.Get(ctx,id);n.Connectivity=Connectivity(n,m.store.now());return n,e}

type Search struct {
	After        string
	State        string
	Group        string
	Query        string
	Connectivity string
	Limit        int
}

// List returns a bounded, stable cursor page. Search and filters are applied
// in SQL so large fleets do not require the browser to download every node.
func (m *Management) List(ctx context.Context, v Search) ([]Node, error) {
	if v.Limit < 1 || v.Limit > 100 ||
		(v.After != "" && !validID(v.After)) ||
		!validText(v.Group, 64) || !validText(v.Query, 128) {
		return nil, ErrInvalidInput
	}
	switch v.State {
	case "", Pending, Approved, Disabled, Revoked:
	default:
		return nil, ErrInvalidInput
	}
	switch v.Connectivity {
	case "", "online", "stale", "unreachable", "unconfigured", "unknown", Pending, Disabled, Revoked:
	default:
		return nil, ErrInvalidInput
	}

	q := m.store.db.WithContext(ctx).Model(&Node{}).Omit("csr").Order("id ASC").Limit(v.Limit)
	if v.After != "" {
		q = q.Where("id > ?", v.After)
	}
	if v.State != "" {
		q = q.Where("state = ?", v.State)
	}
	if v.Group != "" {
		q = q.Where("node_group = ?", v.Group)
	}
	if needle := strings.TrimSpace(v.Query); needle != "" {
		pattern := "%" + strings.ToLower(needle) + "%"
		q = q.Where("LOWER(name) LIKE ? OR LOWER(display_name) LIKE ? OR LOWER(endpoint) LIKE ? OR LOWER(remark) LIKE ?",
			pattern, pattern, pattern, pattern)
	}
	if v.Connectivity != "" {
		cutoff := m.store.now().UTC().Add(-FreshFor)
		switch v.Connectivity {
		case "online", "unreachable", "unconfigured":
			q = q.Where("state = ? AND probe_state = ? AND last_probe_at >= ?", Approved, v.Connectivity, cutoff)
		case "stale":
			q = q.Where("state = ? AND last_probe_at IS NOT NULL AND last_probe_at < ?", Approved, cutoff)
		case "unknown":
			q = q.Where("state = ? AND last_probe_at IS NULL", Approved)
		case Pending, Disabled, Revoked:
			q = q.Where("state = ?", v.Connectivity)
		}
	}

	nodes := make([]Node, 0)
	err := q.Find(&nodes).Error
	if err != nil {
		return nil, err
	}
	now := m.store.now()
	for i := range nodes {
		nodes[i].Connectivity = Connectivity(nodes[i], now)
	}
	return nodes, nil
}

// Groups returns the distinct non-empty group names used by registered nodes.
func (m *Management) Groups(ctx context.Context) ([]string, error) {
	groups := make([]string, 0)
	err := m.store.db.WithContext(ctx).Model(&Node{}).
		Where("node_group <> ''").Distinct().Order("node_group ASC").
		Pluck("node_group", &groups).Error
	return groups, err
}

type NodeSummary struct {
	Total        int64 `json:"total"`
	Pending      int64 `json:"pending"`
	Approved     int64 `json:"approved"`
	Disabled     int64 `json:"disabled"`
	Revoked      int64 `json:"revoked"`
	Online       int64 `json:"online"`
	Stale        int64 `json:"stale"`
	Unreachable  int64 `json:"unreachable"`
	Unconfigured int64 `json:"unconfigured"`
	Unknown      int64 `json:"unknown"`
}

// Summary uses database counts rather than loading all node records.
func (m *Management) Summary(ctx context.Context) (NodeSummary, error) {
	var out NodeSummary
	count := func(dst *int64, query string, args ...any) error {
		return m.store.db.WithContext(ctx).Model(&Node{}).Where(query, args...).Count(dst).Error
	}
	if err := m.store.db.WithContext(ctx).Model(&Node{}).Count(&out.Total).Error; err != nil {
		return out, err
	}
	for _, item := range []struct {
		state string
		dst   *int64
	}{{Pending, &out.Pending}, {Approved, &out.Approved}, {Disabled, &out.Disabled}, {Revoked, &out.Revoked}} {
		if err := count(item.dst, "state = ?", item.state); err != nil {
			return out, err
		}
	}
	cutoff := m.store.now().UTC().Add(-FreshFor)
	for _, item := range []struct {
		state string
		dst   *int64
	}{{"online", &out.Online}, {"unreachable", &out.Unreachable}, {"unconfigured", &out.Unconfigured}} {
		if err := count(item.dst, "state = ? AND probe_state = ? AND last_probe_at >= ?", Approved, item.state, cutoff); err != nil {
			return out, err
		}
	}
	if err := count(&out.Stale, "state = ? AND last_probe_at IS NOT NULL AND last_probe_at < ?", Approved, cutoff); err != nil {
		return out, err
	}
	if err := count(&out.Unknown, "state = ? AND last_probe_at IS NULL", Approved); err != nil {
		return out, err
	}
	return out, nil
}

func (m *Management) ListInvitations(ctx context.Context,after string,limit int)([]Invitation,error){
	if limit<1||limit>100||(after!=""&&!validID(after)){return nil,ErrInvalidInput}
	q:=m.store.db.WithContext(ctx).Model(&Invitation{}).Omit("token_hash").Order("id ASC").Limit(limit)
	if after!=""{q=q.Where("id > ?",after)}
	items:=make([]Invitation,0)
	err:=q.Find(&items).Error
	return items,err
}

func (m *Management) Audit(ctx context.Context,after uint64,limit int)([]AuditEvent,error){
	if limit<1||limit>100||after>1<<63-1{return nil,ErrInvalidInput}
	items:=make([]AuditEvent,0)
	err:=m.store.db.WithContext(ctx).Where("id > ?",after).Order("id ASC").Limit(limit).Find(&items).Error
	return items,err
}

// RecentAudit returns a page newest first. A zero cursor starts at the latest event.
func (m *Management) RecentAudit(ctx context.Context, before uint64, limit int) ([]AuditEvent, error) {
	if limit < 1 || limit > 100 || before > 1<<63-1 {
		return nil, ErrInvalidInput
	}
	items := make([]AuditEvent, 0)
	query := m.store.db.WithContext(ctx).Order("id DESC").Limit(limit)
	if before != 0 {
		query = query.Where("id < ?", before)
	}
	err := query.Find(&items).Error
	return items, err
}

// IssueCertificate is administrator-mediated. Only public certificate
// material is returned; Agent key custody stays on the Agent.
func (m *Management) IssueCertificate(ctx context.Context,actor,id,controlPlaneID string,ca *fleet.CertificateAuthority,ttl time.Duration)([]byte,error){
	return mutate(m,ctx,actor,"certificate.issue",func(s *Store)([]byte,string,error){
		b,e:=s.IssueAgentCredential(ctx,id,controlPlaneID,ca,ttl);return b,id,e
	})
}

// RotateCertificate changes the active leaf pin and records the change atomically.
func (m *Management) RotateCertificate(ctx context.Context, actor, id, controlPlaneID string, ca *fleet.CertificateAuthority, ttl time.Duration, previous string) ([]byte, error) {
	if len(previous) != 64 {
		return nil, ErrInvalidInput
	}
	return mutate(m, ctx, actor, "certificate.rotate", func(s *Store) ([]byte, string, error) {
		cert, err := s.issueAgentCredential(ctx, id, controlPlaneID, ca, ttl, previous)
		return cert, id, err
	})
}

func (m *Management) GetCertificate(ctx context.Context,id string)(AgentCredential,error){
	if !validID(id){return AgentCredential{},ErrInvalidInput}
	var result AgentCredential
	err:=m.store.db.WithContext(ctx).Where("node_id = ? AND EXISTS (SELECT 1 FROM fleet_nodes WHERE id = ? AND state = ?)",id,id,Approved).Take(&result).Error
	if errors.Is(err,gorm.ErrRecordNotFound){return AgentCredential{},ErrNotFound}
	return result,err
}

// AuthorizeAgentPeer applies the live registry state and server certificate pin.
func (m *Management) AuthorizeAgentPeer(ctx context.Context,id,fingerprint string)error{return m.store.AuthorizeAgentPeer(ctx,id,fingerprint)}


// GetApprovedByName resolves only the canonical enrollment name. Display
// labels and caller-provided endpoints are never used for routing.
func(m *Management)GetApprovedByName(ctx context.Context,name string)(Node,error){
	if !namePattern.MatchString(name)||name=="local"{return Node{},ErrInvalidInput}
	var node Node
	err:=m.store.db.WithContext(ctx).Omit("csr").Where("name = ? AND state = ?",name,Approved).Take(&node).Error
	if errors.Is(err,gorm.ErrRecordNotFound){return Node{},ErrNotFound}
	if err!=nil{return Node{},err}
	node.Connectivity=Connectivity(node,m.store.now())
	return node,nil
}
