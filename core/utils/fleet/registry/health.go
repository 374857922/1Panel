package registry

import (
	"context"
	"encoding/json"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
)

const FreshFor=3*time.Minute

func MigrateHealth(db *gorm.DB)error{return db.AutoMigrate(&Node{})}

type HealthStatus struct {
	NodeID string `json:"nodeId"`
	Connectivity string `json:"connectivity"`
	LastProbeAt *time.Time `json:"lastProbeAt"`
	LastSeenAt *time.Time `json:"lastSeenAt"`
	LatencyMs int64 `json:"latencyMs"`
	Health *fleet.Health `json:"health,omitempty"`
}

func Connectivity(n Node,now time.Time)string{
	if n.State!=Approved{return n.State}
	if n.LastProbeAt==nil{return "unknown"}
	if now.Sub(*n.LastProbeAt)>FreshFor{return "stale"}
	switch n.ProbeState{case "online","unreachable","unconfigured":return n.ProbeState}
	return "unknown"
}

func (m *Management) Health(ctx context.Context,id string)(HealthStatus,error){
	n,err:=m.store.Get(ctx,id)
	if err!=nil{return HealthStatus{},err}
	v:=HealthStatus{NodeID:n.ID,Connectivity:Connectivity(n,m.store.now()),LastProbeAt:n.LastProbeAt,LastSeenAt:n.LastSeenAt,LatencyMs:n.ProbeLatencyMs}
	if n.State==Approved&&n.HealthJSON!=""{
		var h fleet.Health
		if json.Unmarshal([]byte(n.HealthJSON),&h)==nil&&h.NodeID==id{v.Health=&h}
	}
	return v,nil
}

// RecordProbe stores only the latest observation for the same enabled
// lifecycle generation. A delayed probe cannot resurrect a revoked node,
// overwrite a newer probe, or cross a disable/enable boundary.
func (m *Management) RecordProbe(ctx context.Context,n Node,started time.Time,state string,h *fleet.Health,latency int64)error{
	if !validID(n.ID)||started.IsZero()||latency<0||latency>60000{return ErrInvalidInput}
	if state!="online"&&state!="unreachable"&&state!="unconfigured"{return ErrInvalidInput}
	if (state=="online")!=(h!=nil){return ErrInvalidInput}
	values:=map[string]any{"last_probe_at":started.UTC(),"probe_state":state,"probe_latency_ms":latency}
	if h!=nil{
		if h.NodeID!=n.ID||h.Protocol!=fleet.ProtocolVersion||(h.Resources!=nil&&!h.Resources.Valid()){return ErrInvalidInput}
		b,err:=json.Marshal(h)
		if err!=nil||len(b)>16384{return ErrInvalidInput}
		values["health_json"]=string(b)
		values["last_seen_at"]=started.UTC()
	}
	return transition(m.store.db.WithContext(ctx).Model(&Node{}).
		Where("id = ? AND state = ? AND probe_generation = ? AND (last_probe_at IS NULL OR last_probe_at < ?)",n.ID,Approved,n.ProbeGeneration,started.UTC()).
		UpdateColumns(values))
}
