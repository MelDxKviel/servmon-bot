// Package target provides one interface for the local machine and remote agents.
package target

import (
	"context"

	"servmon-bot/internal/checks"
	"servmon-bot/internal/docker"
	"servmon-bot/internal/executor"
	"servmon-bot/internal/service"
	"servmon-bot/internal/system"
)

// Capabilities declares optional operations supported by a host.
type Capabilities struct {
	Docker         bool `json:"docker"`
	Exec           bool `json:"exec"`
	Services       bool `json:"services"`
	ServiceControl bool `json:"service_control"`
	Checks         bool `json:"checks"`
}

// Health is returned by agent health endpoints and /hosts.
type Health struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Capabilities Capabilities `json:"capabilities"`
}

// Client represents all operations the bot can perform against a host.
type Client interface {
	ID() string
	Name() string
	Capabilities() Capabilities
	Ping(context.Context) error
	Snapshot(context.Context) (*system.Snapshot, error)
	PerCorePercent(context.Context) ([]float64, error)
	Net(context.Context) ([]system.NetInfo, error)
	TopProcesses(context.Context, int, system.SortBy) ([]system.ProcInfo, error)
	Temperatures(context.Context) ([]system.TempInfo, error)
	Containers(context.Context, bool) ([]docker.Container, error)
	InspectContainer(context.Context, string) (*docker.InspectResult, error)
	ContainerStats(context.Context, string) (*docker.Stats, error)
	ContainerLogs(context.Context, string, int) (string, error)
	ContainerAction(context.Context, string, string) error
	Execute(context.Context, string) (*executor.Result, error)
	Services(context.Context) ([]service.Unit, error)
	ServiceAction(context.Context, string, string) error
	RunChecks(context.Context) (checks.Result, error)
}
