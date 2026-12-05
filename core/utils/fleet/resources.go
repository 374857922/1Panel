package fleet

import "math"

// Resources is an optional point-in-time host sample. Unavailable metrics
// are nil, never reported as zero utilization.
type Resources struct {
	CPUPercent *float64 `json:"cpuPercent,omitempty"`
	MemoryPercent *float64 `json:"memoryPercent,omitempty"`
	RootDiskPercent *float64 `json:"rootDiskPercent,omitempty"`
	Load1 *float64 `json:"load1,omitempty"`
	Load5 *float64 `json:"load5,omitempty"`
	Load15 *float64 `json:"load15,omitempty"`
	NetworkBytesSent uint64 `json:"networkBytesSent,omitempty"`
	NetworkBytesRecv uint64 `json:"networkBytesRecv,omitempty"`
	MemoryTotal uint64 `json:"memoryTotal"`
	MemoryAvailable uint64 `json:"memoryAvailable"`
	RootDiskTotal uint64 `json:"rootDiskTotal"`
	RootDiskFree uint64 `json:"rootDiskFree"`
}

func (r Resources) Valid() bool {
	return validPercent(r.CPUPercent) && validPercent(r.MemoryPercent) && validPercent(r.RootDiskPercent) &&
		validNonNegative(r.Load1) && validNonNegative(r.Load5) && validNonNegative(r.Load15) &&
		r.MemoryAvailable<=r.MemoryTotal && r.RootDiskFree<=r.RootDiskTotal
}

func validPercent(v *float64) bool { return v==nil || (!math.IsNaN(*v) && !math.IsInf(*v,0) && *v>=0 && *v<=100) }
func validNonNegative(v *float64) bool { return v==nil || (!math.IsNaN(*v) && !math.IsInf(*v,0) && *v>=0) }
