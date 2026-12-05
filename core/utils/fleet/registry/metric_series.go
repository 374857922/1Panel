package registry

import (
 "context"
 "time"
)

// Five-minute sample averages. Missing samples remain nil in the chart,
// rather than reporting zero utilization for an offline node.
type MetricBucket struct {
 Epoch int64 `json:"epoch"`
 Samples int `json:"samples"`
 CPU *float64 `json:"cpuPercent"`
 Memory *float64 `json:"memoryPercent"`
 Disk *float64 `json:"rootDiskPercent"`
}
type NodeMetricSeries struct {
 NodeID string `json:"nodeId"`
 Name string `json:"name"`
 Buckets []MetricBucket `json:"buckets"`
}
type MetricSeriesPage struct {
 From int64 `json:"from"`
 To int64 `json:"to"`
 Step int64 `json:"step"`
 Nodes []NodeMetricSeries `json:"nodes"`
}
func(m *Management) MetricSeries(ctx context.Context,ids []string,hours int)(MetricSeriesPage,error){
 out:=MetricSeriesPage{Step:300,Nodes:make([]NodeMetricSeries,0)}
 if len(ids)==0||len(ids)>8||(hours!=1&&hours!=6&&hours!=24){return out,ErrInvalidInput}
 seen:=map[string]bool{}
 for _,id:=range ids{if !validID(id)||seen[id]{return out,ErrInvalidInput};seen[id]=true}
 now:=m.store.now().UTC()
 out.To=now.Unix()/out.Step*out.Step
 out.From=out.To-int64(hours)*3600
 for _,id:=range ids{
  n,err:=m.Get(ctx,id);if err!=nil{return out,err}
  name:=n.DisplayName;if name==""{name=n.Name}
  row:=NodeMetricSeries{NodeID:id,Name:name,Buckets:make([]MetricBucket,0)}
  // Aggregate all samples within the chosen window; avoid truncating a
  // day of 30-second observations to the latest 1000 raw samples.
  err=m.store.db.WithContext(ctx).Model(&MetricSample{}).
   Select("CAST(strftime('%s', observed_at) AS INTEGER) / 300 * 300 AS epoch, COUNT(*) AS samples, AVG(cpu_percent) AS cpu, AVG(memory_percent) AS memory, AVG(root_disk_percent) AS disk").
   Where("node_id = ? AND observed_at >= ? AND observed_at <= ?",id,time.Unix(out.From,0).UTC(),now).
   Group("epoch").Order("epoch ASC").Scan(&row.Buckets).Error
  if err!=nil{return out,err}
  out.Nodes=append(out.Nodes,row)
 }
 return out,nil
}
