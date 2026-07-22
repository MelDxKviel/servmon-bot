// Package system collects host metrics via gopsutil.
package system

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/shirou/gopsutil/v4/sensors"
)

// pseudoFS lists filesystem types that are virtual and not worth reporting.
var pseudoFS = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "overlay": true, "squashfs": true,
	"proc": true, "sysfs": true, "cgroup": true, "cgroup2": true,
	"devfs": true, "fuse.gvfsd-fuse": true, "fuse.portal": true,
	"autofs": true, "mqueue": true, "debugfs": true, "tracefs": true,
	"securityfs": true, "pstore": true, "binfmt_misc": true, "configfs": true,
	"ramfs": true, "nsfs": true, "bpf": true, "hugetlbfs": true,
}

// MemInfo holds RAM usage.
type MemInfo struct {
	Total     uint64
	Used      uint64
	Available uint64
	Percent   float64
}

// SwapInfo holds swap usage.
type SwapInfo struct {
	Total   uint64
	Used    uint64
	Percent float64
}

// DiskInfo holds usage for a single mount point.
type DiskInfo struct {
	Mountpoint string
	Fstype     string
	Total      uint64
	Used       uint64
	Free       uint64
	Percent    float64
}

// LoadInfo holds load averages.
type LoadInfo struct {
	Load1  float64
	Load5  float64
	Load15 float64
}

// HostInfo holds general host information.
type HostInfo struct {
	Hostname        string
	OS              string
	Platform        string
	PlatformVersion string
	KernelVersion   string
	KernelArch      string
	Uptime          time.Duration
	BootTime        time.Time
	Procs           uint64
}

// NetInfo holds counters (and optionally speed) for a network interface.
type NetInfo struct {
	Name        string
	BytesSent   uint64
	BytesRecv   uint64
	PacketsSent uint64
	PacketsRecv uint64
	SentPerSec  float64 // bytes/sec, valid only when a delta was computed
	RecvPerSec  float64
}

// TempInfo holds a single temperature sensor reading.
type TempInfo struct {
	Key  string
	Temp float64
}

// ProcInfo holds a single process summary.
type ProcInfo struct {
	PID     int32
	Name    string
	CPU     float64
	MemRSS  uint64
	MemPerc float32
}

// Snapshot is a full point-in-time view of the host.
type Snapshot struct {
	CPUPercent   float64
	Cores        int
	Mem          MemInfo
	Swap         SwapInfo
	Disks        []DiskInfo
	Load         LoadInfo
	Host         HostInfo
	Temperatures []TempInfo
	TakenAt      time.Time
}

// netSample stores the previous net counters for speed calculation.
type netSample struct {
	counters map[string]net.IOCountersStat
	at       time.Time
}

// Collector gathers host metrics. It is safe for concurrent use.
type Collector struct {
	mu      sync.Mutex
	lastNet *netSample
}

// New returns a ready Collector.
func New() *Collector {
	return &Collector{}
}

// Collect gathers a full snapshot used by /status and the alert engine.
func (c *Collector) Collect(ctx context.Context) (*Snapshot, error) {
	snap := &Snapshot{TakenAt: time.Now()}
	var cpuOK, memOK, hostOK bool

	// CPU: short blocking sample for overall load.
	if pct, err := cpu.PercentWithContext(ctx, 500*time.Millisecond, false); err == nil && len(pct) > 0 {
		snap.CPUPercent = pct[0]
		cpuOK = true
	}
	if n, err := cpu.CountsWithContext(ctx, true); err == nil {
		snap.Cores = n
	}

	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		snap.Mem = MemInfo{Total: vm.Total, Used: vm.Used, Available: vm.Available, Percent: vm.UsedPercent}
		memOK = true
	}
	if sm, err := mem.SwapMemoryWithContext(ctx); err == nil {
		snap.Swap = SwapInfo{Total: sm.Total, Used: sm.Used, Percent: sm.UsedPercent}
	}

	snap.Disks = c.Disks(ctx)

	if l, err := load.AvgWithContext(ctx); err == nil {
		snap.Load = LoadInfo{Load1: l.Load1, Load5: l.Load5, Load15: l.Load15}
	}

	if h, err := host.InfoWithContext(ctx); err == nil {
		hostOK = true
		snap.Host = HostInfo{
			Hostname:        h.Hostname,
			OS:              h.OS,
			Platform:        h.Platform,
			PlatformVersion: h.PlatformVersion,
			KernelVersion:   h.KernelVersion,
			KernelArch:      h.KernelArch,
			Uptime:          time.Duration(h.Uptime) * time.Second,
			BootTime:        time.Unix(int64(h.BootTime), 0),
			Procs:           h.Procs,
		}
	}
	snap.Temperatures = c.Temperatures(ctx)
	if !cpuOK && !memOK && !hostOK {
		return nil, fmt.Errorf("core host metrics are unavailable")
	}

	return snap, nil
}

// Disks returns usage for every real (non-pseudo) mount point.
func (c *Collector) Disks(ctx context.Context) []DiskInfo {
	parts, err := disk.PartitionsWithContext(ctx, false)
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []DiskInfo
	for _, p := range parts {
		if pseudoFS[strings.ToLower(p.Fstype)] {
			continue
		}
		if seen[p.Mountpoint] {
			continue
		}
		seen[p.Mountpoint] = true
		u, err := disk.UsageWithContext(ctx, p.Mountpoint)
		if err != nil || u.Total == 0 {
			continue
		}
		out = append(out, DiskInfo{
			Mountpoint: p.Mountpoint,
			Fstype:     p.Fstype,
			Total:      u.Total,
			Used:       u.Used,
			Free:       u.Free,
			Percent:    u.UsedPercent,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mountpoint < out[j].Mountpoint })
	return out
}

// PerCorePercent returns per-core CPU utilisation.
func (c *Collector) PerCorePercent(ctx context.Context) ([]float64, error) {
	return cpu.PercentWithContext(ctx, 500*time.Millisecond, true)
}

// Net returns per-interface counters and, when a previous sample exists, speeds.
func (c *Collector) Net(ctx context.Context) ([]NetInfo, error) {
	counters, err := net.IOCountersWithContext(ctx, true)
	if err != nil {
		return nil, err
	}
	now := time.Now()

	c.mu.Lock()
	prev := c.lastNet
	cur := &netSample{counters: make(map[string]net.IOCountersStat, len(counters)), at: now}
	for _, ct := range counters {
		cur.counters[ct.Name] = ct
	}
	c.lastNet = cur
	c.mu.Unlock()

	out := make([]NetInfo, 0, len(counters))
	for _, ct := range counters {
		ni := NetInfo{
			Name:        ct.Name,
			BytesSent:   ct.BytesSent,
			BytesRecv:   ct.BytesRecv,
			PacketsSent: ct.PacketsSent,
			PacketsRecv: ct.PacketsRecv,
		}
		if prev != nil {
			if pc, ok := prev.counters[ct.Name]; ok {
				dt := now.Sub(prev.at).Seconds()
				if dt > 0 {
					if ct.BytesSent >= pc.BytesSent {
						ni.SentPerSec = float64(ct.BytesSent-pc.BytesSent) / dt
					}
					if ct.BytesRecv >= pc.BytesRecv {
						ni.RecvPerSec = float64(ct.BytesRecv-pc.BytesRecv) / dt
					}
				}
			}
		}
		out = append(out, ni)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].BytesRecv+out[i].BytesSent > out[j].BytesRecv+out[j].BytesSent
	})
	return out, nil
}

// Temperatures returns sensor readings; may be empty on unsupported hosts.
func (c *Collector) Temperatures(ctx context.Context) []TempInfo {
	temps, err := sensors.TemperaturesWithContext(ctx)
	if err != nil && len(temps) == 0 {
		return nil
	}
	out := make([]TempInfo, 0, len(temps))
	for _, t := range temps {
		if t.Temperature == 0 {
			continue
		}
		out = append(out, TempInfo{Key: t.SensorKey, Temp: t.Temperature})
	}
	return out
}

// SortBy selects the ordering for TopProcesses.
type SortBy int

const (
	// SortByCPU orders processes by CPU usage descending.
	SortByCPU SortBy = iota
	// SortByMem orders processes by resident memory descending.
	SortByMem
)

// TopProcesses returns the top-n processes ordered by CPU or memory.
func (c *Collector) TopProcesses(ctx context.Context, n int, by SortBy) ([]ProcInfo, error) {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	infos := make([]ProcInfo, 0, len(procs))
	for _, p := range procs {
		name, _ := p.NameWithContext(ctx)
		if name == "" {
			continue
		}
		cpuP, _ := p.CPUPercentWithContext(ctx)
		memP, _ := p.MemoryPercentWithContext(ctx)
		var rss uint64
		if mi, err := p.MemoryInfoWithContext(ctx); err == nil && mi != nil {
			rss = mi.RSS
		}
		infos = append(infos, ProcInfo{PID: p.Pid, Name: name, CPU: cpuP, MemRSS: rss, MemPerc: memP})
	}

	switch by {
	case SortByMem:
		sort.Slice(infos, func(i, j int) bool { return infos[i].MemRSS > infos[j].MemRSS })
	default:
		sort.Slice(infos, func(i, j int) bool { return infos[i].CPU > infos[j].CPU })
	}
	if len(infos) > n {
		infos = infos[:n]
	}
	return infos, nil
}
