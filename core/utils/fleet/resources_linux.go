//go:build linux

package fleet

import (
	"context"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

func collectResources(ctx context.Context)*Resources {
	r:=&Resources{}
	if v,err:=cpu.PercentWithContext(ctx,200*time.Millisecond,false);err==nil&&len(v)==1&&v[0]>=0&&v[0]<=100{r.CPUPercent=&v[0]}
	if v,err:=mem.VirtualMemoryWithContext(ctx);err==nil&&v.Available<=v.Total{r.MemoryTotal=v.Total;r.MemoryAvailable=v.Available}
	if v,err:=disk.UsageWithContext(ctx,"/");err==nil&&v.Free<=v.Total{r.RootDiskTotal=v.Total;r.RootDiskFree=v.Free}
	return r
}
