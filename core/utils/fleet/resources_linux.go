//go:build linux

package fleet

import (
	"context"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/mem"
)

func collectResources(ctx context.Context)*Resources {
	r:=&Resources{}
	if v,err:=cpu.PercentWithContext(ctx,200*time.Millisecond,false);err==nil&&len(v)==1&&v[0]>=0&&v[0]<=100{r.CPUPercent=&v[0]}
	if v,err:=mem.VirtualMemoryWithContext(ctx);err==nil&&v.Available<=v.Total{r.MemoryTotal=v.Total;r.MemoryAvailable=v.Available;p:=v.UsedPercent;if p>=0&&p<=100{r.MemoryPercent=&p}}
	if v,err:=disk.UsageWithContext(ctx,"/");err==nil&&v.Free<=v.Total{r.RootDiskTotal=v.Total;r.RootDiskFree=v.Free;p:=v.UsedPercent;if p>=0&&p<=100{r.RootDiskPercent=&p}}
	if v,err:=load.AvgWithContext(ctx);err==nil{r.Load1=&v.Load1;r.Load5=&v.Load5;r.Load15=&v.Load15}
	if v,err:=net.IOCountersWithContext(ctx,false);err==nil&&len(v)>0{r.NetworkBytesSent=v[0].BytesSent;r.NetworkBytesRecv=v[0].BytesRecv}
	return r
}
