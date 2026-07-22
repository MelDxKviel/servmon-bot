// Package checks runs lower-frequency maintenance checks.
package checks

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"servmon-bot/internal/system"
)

// DiskFinding reports a mount below the configured free-space floor.
type DiskFinding struct {
	Mountpoint string `json:"mountpoint"`
	FreeBytes  uint64 `json:"free_bytes"`
}

// Result is the latest scheduled maintenance result.
type Result struct {
	At                  time.Time     `json:"at"`
	PackageCheckEnabled bool          `json:"package_check_enabled"`
	PackageUpdates      int           `json:"package_updates"`
	PackageOutput       string        `json:"package_output,omitempty"`
	PackageError        string        `json:"package_error,omitempty"`
	LowDisks            []DiskFinding `json:"low_disks,omitempty"`
}

// Healthy reports whether no actionable finding was detected.
func (r Result) Healthy() bool {
	return r.PackageError == "" && r.PackageUpdates == 0 && len(r.LowDisks) == 0
}

// Manager performs local checks.
type Manager struct {
	enabled        bool
	shell          string
	packageCommand string
	diskFreeMin    uint64
	timeout        time.Duration
}

// New creates a checker. The package command is intentionally explicit: an
// empty command disables package checks while keeping disk checks active.
func New(enabled bool, shell, packageCommand string, diskFreeMinGB float64) *Manager {
	if shell == "" {
		shell = "/bin/sh"
	}
	if diskFreeMinGB < 0 {
		diskFreeMinGB = 0
	}
	return &Manager{
		enabled: enabled, shell: shell, packageCommand: strings.TrimSpace(packageCommand),
		diskFreeMin: uint64(diskFreeMinGB * 1024 * 1024 * 1024), timeout: 2 * time.Minute,
	}
}

// Run checks package updates and free space using an already collected snapshot.
func (m *Manager) Run(ctx context.Context, snap *system.Snapshot) Result {
	r := Result{At: time.Now(), PackageCheckEnabled: m.enabled && m.packageCommand != ""}
	if !m.enabled {
		return r
	}
	for _, d := range snap.Disks {
		if m.diskFreeMin > 0 && d.Free < m.diskFreeMin {
			r.LowDisks = append(r.LowDisks, DiskFinding{Mountpoint: d.Mountpoint, FreeBytes: d.Free})
		}
	}
	if m.packageCommand == "" {
		return r
	}
	cmdCtx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, m.shell, "-c", m.packageCommand).CombinedOutput()
	if err != nil {
		r.PackageError = fmt.Sprintf("%v", err)
	}
	text := strings.TrimSpace(string(out))
	if len(text) > 4000 {
		text = text[:4000] + "…"
	}
	r.PackageOutput = text
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			r.PackageUpdates++
		}
	}
	return r
}
