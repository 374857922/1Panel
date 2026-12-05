package fleet

// Resources is an optional point-in-time host sample. Unavailable metrics
// are nil, never reported as zero utilization.
type Resources struct {
	CPUPercent *float64 `json:"cpuPercent,omitempty"`
	MemoryTotal uint64 `json:"memoryTotal"`
	MemoryAvailable uint64 `json:"memoryAvailable"`
	RootDiskTotal uint64 `json:"rootDiskTotal"`
	RootDiskFree uint64 `json:"rootDiskFree"`
}

func (r Resources) Valid() bool {
	return (r.CPUPercent==nil||(*r.CPUPercent>=0&&*r.CPUPercent<=100)) &&
		r.MemoryAvailable<=r.MemoryTotal && r.RootDiskFree<=r.RootDiskTotal
}
