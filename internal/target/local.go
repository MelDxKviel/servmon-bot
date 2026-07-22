package target

import (
	"context"
	"fmt"

	"servmon-bot/internal/checks"
	"servmon-bot/internal/docker"
	"servmon-bot/internal/executor"
	"servmon-bot/internal/service"
	"servmon-bot/internal/system"
)

// Local adapts collectors and controllers on the current machine.
type Local struct {
	id, name string
	sys      *system.Collector
	docker   *docker.Client
	exec     *executor.Executor
	services *service.Manager
	checks   *checks.Manager
	caps     Capabilities
}

// NewLocal creates a local target.
func NewLocal(id, name string, sys *system.Collector, dock *docker.Client, ex *executor.Executor,
	services *service.Manager, checker *checks.Manager, caps Capabilities) *Local {
	if name == "" {
		name = id
	}
	return &Local{id: id, name: name, sys: sys, docker: dock, exec: ex, services: services, checks: checker, caps: caps}
}

func (l *Local) ID() string                                             { return l.id }
func (l *Local) Name() string                                           { return l.name }
func (l *Local) Capabilities() Capabilities                             { return l.caps }
func (l *Local) Ping(context.Context) error                             { return nil }
func (l *Local) Snapshot(ctx context.Context) (*system.Snapshot, error) { return l.sys.Collect(ctx) }
func (l *Local) PerCorePercent(ctx context.Context) ([]float64, error) {
	return l.sys.PerCorePercent(ctx)
}
func (l *Local) Net(ctx context.Context) ([]system.NetInfo, error) { return l.sys.Net(ctx) }
func (l *Local) TopProcesses(ctx context.Context, n int, by system.SortBy) ([]system.ProcInfo, error) {
	return l.sys.TopProcesses(ctx, n, by)
}
func (l *Local) Temperatures(ctx context.Context) ([]system.TempInfo, error) {
	return l.sys.Temperatures(ctx), nil
}

func (l *Local) Containers(ctx context.Context, all bool) ([]docker.Container, error) {
	if l.docker == nil {
		return nil, fmt.Errorf("docker is disabled")
	}
	return l.docker.List(ctx, all)
}
func (l *Local) InspectContainer(ctx context.Context, id string) (*docker.InspectResult, error) {
	if l.docker == nil {
		return nil, fmt.Errorf("docker is disabled")
	}
	return l.docker.Inspect(ctx, id)
}
func (l *Local) ContainerStats(ctx context.Context, id string) (*docker.Stats, error) {
	if l.docker == nil {
		return nil, fmt.Errorf("docker is disabled")
	}
	return l.docker.Stats(ctx, id)
}
func (l *Local) ContainerLogs(ctx context.Context, id string, tail int) (string, error) {
	if l.docker == nil {
		return "", fmt.Errorf("docker is disabled")
	}
	return l.docker.Logs(ctx, id, tail)
}
func (l *Local) ContainerAction(ctx context.Context, id, action string) error {
	if l.docker == nil {
		return fmt.Errorf("docker is disabled")
	}
	switch action {
	case "start":
		return l.docker.Start(ctx, id)
	case "stop":
		return l.docker.Stop(ctx, id)
	case "restart":
		return l.docker.Restart(ctx, id)
	default:
		return fmt.Errorf("unsupported container action %q", action)
	}
}
func (l *Local) Execute(ctx context.Context, command string) (*executor.Result, error) {
	if l.exec == nil {
		return nil, executor.ErrDisabled
	}
	return l.exec.Run(ctx, command)
}
func (l *Local) Services(ctx context.Context) ([]service.Unit, error) {
	if l.services == nil {
		return nil, service.ErrUnavailable
	}
	return l.services.List(ctx)
}
func (l *Local) ServiceAction(ctx context.Context, unit, action string) error {
	if l.services == nil {
		return service.ErrUnavailable
	}
	return l.services.Action(ctx, unit, action)
}
func (l *Local) RunChecks(ctx context.Context) (checks.Result, error) {
	if l.checks == nil {
		return checks.Result{}, fmt.Errorf("scheduled checks are disabled")
	}
	snap, err := l.sys.Collect(ctx)
	if err != nil {
		return checks.Result{}, err
	}
	return l.checks.Run(ctx, snap), nil
}
