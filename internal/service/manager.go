// Package service monitors and optionally controls systemd services.
package service

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	// ErrUnavailable indicates that systemd is not present on this host.
	ErrUnavailable = errors.New("systemd is unavailable")
	// ErrControlDisabled indicates that mutations were not enabled.
	ErrControlDisabled = errors.New("systemd service control is disabled")
	unitPattern        = regexp.MustCompile(`^[A-Za-z0-9_.@:-]+\.service$`)
)

// Unit is a compact systemd service status.
type Unit struct {
	Name        string `json:"name"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

// Manager invokes systemctl with fixed arguments (never through a shell).
type Manager struct {
	enabled      bool
	control      bool
	watch        map[string]bool
	command      string
	commandLimit time.Duration
}

// New creates a service manager.
func New(enabled, control bool, watch []string) *Manager {
	w := make(map[string]bool, len(watch))
	for _, name := range watch {
		name = normalizeUnit(name)
		if name != "" {
			w[name] = true
		}
	}
	return &Manager{enabled: enabled, control: control, watch: w, command: "systemctl", commandLimit: 15 * time.Second}
}

func normalizeUnit(name string) string {
	name = strings.TrimSpace(name)
	if name != "" && !strings.Contains(name, ".") {
		name += ".service"
	}
	return name
}

// List returns watched services, or all services when WATCH_SERVICES is empty.
func (m *Manager) List(ctx context.Context) ([]Unit, error) {
	if !m.enabled {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, m.commandLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, m.command,
		"list-units", "--type=service", "--all", "--no-legend", "--plain", "--no-pager").Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, ErrUnavailable
		}
		return nil, fmt.Errorf("systemctl list-units: %w", err)
	}
	var units []Unit
	for _, raw := range strings.Split(string(out), "\n") {
		fields := strings.Fields(raw)
		if len(fields) < 4 {
			continue
		}
		name := fields[0]
		if len(m.watch) > 0 && !m.watch[name] {
			continue
		}
		desc := ""
		if len(fields) > 4 {
			desc = strings.Join(fields[4:], " ")
		}
		units = append(units, Unit{Name: name, Load: fields[1], Active: fields[2], Sub: fields[3], Description: desc})
	}
	sort.Slice(units, func(i, j int) bool { return units[i].Name < units[j].Name })
	return units, nil
}

// Action starts, stops, or restarts a validated service unit.
func (m *Manager) Action(ctx context.Context, unit, action string) error {
	if !m.enabled {
		return ErrUnavailable
	}
	if !m.control {
		return ErrControlDisabled
	}
	unit = normalizeUnit(unit)
	if !unitPattern.MatchString(unit) {
		return fmt.Errorf("invalid systemd unit %q", unit)
	}
	if len(m.watch) > 0 && !m.watch[unit] {
		return fmt.Errorf("unit %q is not in WATCH_SERVICES", unit)
	}
	if action != "start" && action != "stop" && action != "restart" {
		return fmt.Errorf("unsupported service action %q", action)
	}
	ctx, cancel := context.WithTimeout(ctx, m.commandLimit)
	defer cancel()
	if out, err := exec.CommandContext(ctx, m.command, action, unit).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", action, err, strings.TrimSpace(string(out)))
	}
	return nil
}
