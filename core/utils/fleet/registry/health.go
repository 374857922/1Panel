package registry

import (
	"context"
	"encoding/json"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"gorm.io/gorm"
)

const FreshFor=3*time.Minute
const MetricRetention=14*24*time.Hour

func MigrateHealth(db *gorm.DB)error{return db.AutoMigrate(&Node{},&MetricSample{})}

type MetricSample struct {
	ID uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	NodeID string `gorm:"not null;size:36;index:idx_fleet_metric_node_time,priority:1" json:"nodeId"`
	ObservedAt time.Time `gorm:"not null;index:idx_fleet_metric_node_time,priority:2" json:"observedAt"`
	CPUPercent *float64 `json:"cpuPercent,omitempty"`
	MemoryPercent *float64 `json:"memoryPercent,omitempty"`
	MemoryTotal uint64 `json:"memoryTotal"`
	MemoryAvailable uint64 `json:"memoryAvailable"`
	RootDiskPercent *float64 `json:"rootDiskPercent,omitempty"`
	RootDiskTotal uint64 `json:"rootDiskTotal"`
	RootDiskFree uint64 `json:"rootDiskFree"`
	Load1 *float64 `json:"load1,omitempty"`
	Load5 *float64 `json:"load5,omitempty"`
	Load15 *float64 `json:"load15,omitempty"`
	NetworkBytesSent uint64 `json:"networkBytesSent"`
	NetworkBytesRecv uint64 `json:"networkBytesRecv"`
}
func(MetricSample)TableName()string{return "fleet_metric_samples"}
func MigrateMetrics(db *gorm.DB)error{return db.AutoMigrate(&MetricSample{})}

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
 _,err:=m.RecordProbeTransition(ctx,n,started,state,h,latency)
 return err
}

// RecordProbeTransition persists health and its state-transition audit together.
// Callers notify only after this transaction has committed.
func (m *Management) RecordProbeTransition(ctx context.Context,n Node,started time.Time,state string,h *fleet.Health,latency int64)(string,error){
	if !validID(n.ID)||started.IsZero()||latency<0||latency>60000{return "",ErrInvalidInput}
	if state!="online"&&state!="unreachable"&&state!="unconfigured"{return "",ErrInvalidInput}
	if (state=="online")!=(h!=nil){return "",ErrInvalidInput}
	values:=map[string]any{"last_probe_at":started.UTC(),"probe_state":state,"probe_latency_ms":latency}
	if h!=nil{
		if h.NodeID!=n.ID||h.Protocol!=fleet.ProtocolVersion||(h.Resources!=nil&&!h.Resources.Valid()){return "",ErrInvalidInput}
		b,err:=json.Marshal(h)
		if err!=nil||len(b)>16384{return "",ErrInvalidInput}
		values["health_json"]=string(b)
		values["last_seen_at"]=started.UTC()
	}
	event:=""
 err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
        var previous Node
        if err:=tx.Select("id","probe_state").Where("id = ? AND state = ? AND probe_generation = ?",n.ID,Approved,n.ProbeGeneration).Take(&previous).Error;err!=nil{
            if err==gorm.ErrRecordNotFound{return ErrStateConflict};return err
        }
		updated:=tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ? AND (last_probe_at IS NULL OR last_probe_at < ?)",n.ID,Approved,n.ProbeGeneration,started.UTC()).UpdateColumns(values)
		if err:=transition(updated);err!=nil{return err}
		if h!=nil&&h.Resources!=nil{
			r:=h.Resources
			sample:=MetricSample{NodeID:n.ID,ObservedAt:started.UTC(),CPUPercent:r.CPUPercent,MemoryPercent:r.MemoryPercent,MemoryTotal:r.MemoryTotal,MemoryAvailable:r.MemoryAvailable,RootDiskPercent:r.RootDiskPercent,RootDiskTotal:r.RootDiskTotal,RootDiskFree:r.RootDiskFree,Load1:r.Load1,Load5:r.Load5,Load15:r.Load15,NetworkBytesSent:r.NetworkBytesSent,NetworkBytesRecv:r.NetworkBytesRecv}
			if err:=tx.Create(&sample).Error;err!=nil{return err}
			if err:=tx.Where("node_id = ? AND observed_at < ?",n.ID,started.UTC().Add(-MetricRetention)).Delete(&MetricSample{}).Error;err!=nil{return err}
		}
        if previous.ProbeState!=state{
            switch state{
            case "unreachable":event="fleet.health.unreachable"
            case "unconfigured":event="fleet.health.unconfigured"
            case "online":
                if previous.ProbeState=="unreachable"||previous.ProbeState=="unconfigured"{event="fleet.health.recovered"}
            }
        }
        if event!=""{
            if err:=tx.Create(&AuditEvent{Actor:"fleet-monitor",Action:event,TargetID:n.ID,ResourceType:"node",ResourceID:n.ID,Outcome:state,CreatedAt:started.UTC()}).Error;err!=nil{return err}
        }
		return nil
	})
 if err!=nil{return "",err}
 return event,nil
}

func(m *Management)Metrics(ctx context.Context,nodeID string,from,to time.Time,limit int)([]MetricSample,error){
	if !validID(nodeID)||limit<1||limit>1000{return nil,ErrInvalidInput}
	now:=m.store.now().UTC()
	if to.IsZero(){to=now}
	if from.IsZero(){from=to.Add(-24*time.Hour)}
	if to.After(now.Add(5*time.Minute))||!from.Before(to)||to.Sub(from)>MetricRetention{return nil,ErrInvalidInput}
	if _,err:=m.store.Get(ctx,nodeID);err!=nil{return nil,err}
	items:=make([]MetricSample,0)
	err:=m.store.db.WithContext(ctx).Where("node_id = ? AND observed_at >= ? AND observed_at <= ?",nodeID,from.UTC(),to.UTC()).Order("observed_at DESC").Limit(limit).Find(&items).Error
	for i,j:=0,len(items)-1;i<j;i,j=i+1,j-1{items[i],items[j]=items[j],items[i]}
	return items,err
}

type ResourceNode struct {
	NodeID string `json:"nodeId"`
	Name string `json:"name"`
	Group string `json:"group"`
	Connectivity string `json:"connectivity"`
	LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
	LatencyMS int64 `json:"latencyMs"`
	CPUs int `json:"cpus,omitempty"`
	Arch string `json:"arch,omitempty"`
	OS string `json:"os,omitempty"`
	Distribution string `json:"distribution,omitempty"`
	DistributionVersion string `json:"distributionVersion,omitempty"`
	DistributionName string `json:"distributionName,omitempty"`
	Resources *fleet.Resources `json:"resources,omitempty"`
}
type ResourceInventory struct {
	Nodes []ResourceNode `json:"nodes"`
	NextAfter string `json:"nextAfter,omitempty"`
}
// Read one bounded registry page without a network fan-out or N+1 query.
// Never aggregate stale/offline observations into current utilization.
func(m *Management) ResourceInventory(ctx context.Context,after,group string,limit int)(ResourceInventory,error){
	nodes,err:=m.List(ctx,Search{After:after,Group:group,State:Approved,Limit:limit})
	out:=ResourceInventory{Nodes:make([]ResourceNode,0,len(nodes))}
	if err!=nil{return out,err}
	for _,n:=range nodes{
		name:=n.DisplayName;if name==""{name=n.Name}
		item:=ResourceNode{NodeID:n.ID,Name:name,Group:n.Group,Connectivity:n.Connectivity,LastSeenAt:n.LastSeenAt,LatencyMS:n.ProbeLatencyMs}
		var health fleet.Health
		if n.Connectivity=="online"&&json.Unmarshal([]byte(n.HealthJSON),&health)==nil&&health.NodeID==n.ID{
			item.CPUs=health.CPUs;item.Arch=health.Arch;item.OS=health.OS;item.Distribution=health.Distribution;item.DistributionVersion=health.DistributionVersion;item.DistributionName=health.DistributionName
			if health.Resources!=nil&&health.Resources.Valid(){item.Resources=health.Resources}
		}
		out.Nodes=append(out.Nodes,item)
	}
	if len(nodes)==limit{out.NextAfter=nodes[len(nodes)-1].ID}
	return out,nil
}

func(m *Management) RecentHealthAlerts(ctx context.Context,before uint64,limit int)([]AuditEvent,error){
 if limit<1||limit>100||before>1<<63-1{return nil,ErrInvalidInput}
 items:=make([]AuditEvent,0)
 q:=m.store.db.WithContext(ctx).Where("action IN ?",[]string{"fleet.health.unreachable","fleet.health.unconfigured","fleet.health.recovered"}).Order("id DESC").Limit(limit)
 if before!=0{q=q.Where("id < ?",before)}
 err:=q.Find(&items).Error
 return items,err
}
