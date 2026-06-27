package docker

import (
	"math"
	"testing"
)

func TestCalcCPUPercent(t *testing.T) {
	var raw statsJSON
	raw.CPUStats.CPUUsage.TotalUsage = 200
	raw.PreCPU.CPUUsage.TotalUsage = 100
	raw.CPUStats.SystemUsage = 2000
	raw.PreCPU.SystemUsage = 1000
	raw.CPUStats.OnlineCPUs = 2

	// (100/1000) * 2 * 100 = 20%
	got := calcCPUPercent(raw)
	if math.Abs(got-20.0) > 0.001 {
		t.Fatalf("calcCPUPercent = %v, want 20", got)
	}
}

func TestCalcCPUPercentNoSystemDelta(t *testing.T) {
	var raw statsJSON
	raw.CPUStats.CPUUsage.TotalUsage = 200
	raw.PreCPU.CPUUsage.TotalUsage = 100
	// systemDelta == 0 must not divide by zero.
	if got := calcCPUPercent(raw); got != 0 {
		t.Fatalf("calcCPUPercent with zero system delta = %v, want 0", got)
	}
}

func TestCalcCPUPercentFallbackCPUCount(t *testing.T) {
	var raw statsJSON
	raw.CPUStats.CPUUsage.TotalUsage = 150
	raw.PreCPU.CPUUsage.TotalUsage = 100
	raw.CPUStats.SystemUsage = 1500
	raw.PreCPU.SystemUsage = 1000
	raw.CPUStats.CPUUsage.PercpuUsage = []uint64{1, 2, 3, 4} // OnlineCPUs is 0

	// (50/500) * 4 * 100 = 40%
	if got := calcCPUPercent(raw); math.Abs(got-40.0) > 0.001 {
		t.Fatalf("calcCPUPercent fallback = %v, want 40", got)
	}
}
