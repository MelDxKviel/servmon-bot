// Package alerts evaluates metric thresholds and pushes Telegram notifications.
package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"servmon-bot/internal/docker"
	"servmon-bot/internal/settings"
	"servmon-bot/internal/system"
	"servmon-bot/internal/target"
)

// Notifier sends an alert message (HTML formatted) somewhere.
type Notifier func(ctx context.Context, text string) error

// Config controls the alert engine.
type Config struct {
	PollInterval    time.Duration
	CPUThreshold    float64
	MemThreshold    float64
	DiskThreshold   float64
	LoadThreshold   float64
	Cooldown        time.Duration
	WatchContainers []string
	WatchServices   []string
	DockerEnabled   bool
	SystemdEnabled  bool
}

// Engine periodically evaluates rules and notifies on threshold breaches.
type Engine struct {
	cfg          Config
	sys          *system.Collector
	docker       *docker.Client
	targets      *target.Registry
	settings     *settings.Store
	notify       Notifier
	log          *slog.Logger
	watchSet     map[string]bool
	serviceWatch map[string]bool

	mu             sync.Mutex
	states         map[string]*RuleState
	seenContainers map[string]map[string]bool
}

// New creates an Engine. docker may be nil when Docker is disabled.
func New(cfg Config, sys *system.Collector, dock *docker.Client, notify Notifier, log *slog.Logger) *Engine {
	watch := make(map[string]bool, len(cfg.WatchContainers))
	for _, name := range cfg.WatchContainers {
		name = strings.TrimSpace(name)
		if name != "" {
			watch[name] = true
		}
	}
	return &Engine{
		cfg:            cfg,
		sys:            sys,
		docker:         dock,
		notify:         notify,
		log:            log,
		watchSet:       watch,
		serviceWatch:   stringSet(cfg.WatchServices),
		states:         make(map[string]*RuleState),
		seenContainers: make(map[string]map[string]bool),
	}
}

// NewMulti creates an engine that evaluates every host in a registry.
func NewMulti(cfg Config, targets *target.Registry, values *settings.Store, notify Notifier, log *slog.Logger) *Engine {
	e := New(cfg, nil, nil, notify, log)
	e.targets = targets
	e.settings = values
	return e
}

func stringSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out[value] = true
		}
	}
	return out
}

// Run evaluates rules every PollInterval until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) {
	if e.cfg.PollInterval <= 0 {
		e.cfg.PollInterval = time.Minute
	}
	ticker := time.NewTicker(e.cfg.PollInterval)
	defer ticker.Stop()

	e.log.Info("alert engine started", "interval", e.cfg.PollInterval.String())
	e.evaluate(ctx)
	for {
		select {
		case <-ctx.Done():
			e.log.Info("alert engine stopped")
			return
		case <-ticker.C:
			e.evaluate(ctx)
		}
	}
}

// States returns a snapshot of all known rule states, sorted by key.
func (e *Engine) States() []RuleState {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]RuleState, 0, len(e.states))
	for _, s := range e.states {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// StatesFor returns known states for one host.
func (e *Engine) StatesFor(hostID string) []RuleState {
	all := e.States()
	out := all[:0]
	for _, state := range all {
		if state.HostID == hostID || (state.HostID == "" && hostID == "local") {
			out = append(out, state)
		}
	}
	return out
}

// evaluate gathers metrics once and reconciles every rule.
func (e *Engine) evaluate(ctx context.Context) {
	if e.targets != nil {
		var wg sync.WaitGroup
		limit := make(chan struct{}, 8)
		for _, client := range e.targets.All() {
			wg.Add(1)
			go func(client target.Client) {
				defer wg.Done()
				select {
				case limit <- struct{}{}:
					defer func() { <-limit }()
				case <-ctx.Done():
					return
				}
				e.evaluateTarget(ctx, client)
			}(client)
		}
		wg.Wait()
		return
	}
	if e.sys == nil {
		return
	}
	snap, err := e.sys.Collect(ctx)
	if err != nil {
		e.log.Error("alert collect failed", "err", err)
		return
	}

	e.check(ctx, "cpu", "CPU", snap.CPUPercent > e.cfg.CPUThreshold, fmt.Sprintf("%.0f%%", snap.CPUPercent))
	e.check(ctx, "mem", "Memory", snap.Mem.Percent > e.cfg.MemThreshold, fmt.Sprintf("%.0f%%", snap.Mem.Percent))
	for _, d := range snap.Disks {
		e.check(ctx, "disk:"+d.Mountpoint, "Disk "+d.Mountpoint,
			d.Percent > e.cfg.DiskThreshold, fmt.Sprintf("%.0f%%", d.Percent))
	}
	if e.cfg.LoadThreshold > 0 {
		e.check(ctx, "load", "Load (1m)", snap.Load.Load1 > e.cfg.LoadThreshold,
			fmt.Sprintf("%.2f", snap.Load.Load1))
	}

	e.checkContainers(ctx)
}

func (e *Engine) evaluateTarget(ctx context.Context, client target.Client) {
	hostID, hostName := client.ID(), client.Name()
	if err := client.Ping(ctx); err != nil {
		e.checkHost(ctx, hostID, "reachable", hostName+" reachable", true, err.Error())
		return
	}
	snap, err := client.Snapshot(ctx)
	if err != nil {
		e.checkHost(ctx, hostID, "reachable", hostName+" reachable", true, err.Error())
		return
	}
	e.checkHost(ctx, hostID, "reachable", hostName+" reachable", false, "online")
	t := settings.Thresholds{CPU: e.cfg.CPUThreshold, Mem: e.cfg.MemThreshold, Disk: e.cfg.DiskThreshold, Load: e.cfg.LoadThreshold}
	if e.settings != nil {
		t = e.settings.ForHost(hostID)
	}
	e.checkHost(ctx, hostID, "cpu", hostName+" CPU", snap.CPUPercent > t.CPU, fmt.Sprintf("%.0f%%", snap.CPUPercent))
	e.checkHost(ctx, hostID, "mem", hostName+" Memory", snap.Mem.Percent > t.Mem, fmt.Sprintf("%.0f%%", snap.Mem.Percent))
	for _, d := range snap.Disks {
		e.checkHost(ctx, hostID, "disk:"+d.Mountpoint, hostName+" Disk "+d.Mountpoint, d.Percent > t.Disk, fmt.Sprintf("%.0f%%", d.Percent))
	}
	if t.Load > 0 {
		e.checkHost(ctx, hostID, "load", hostName+" Load (1m)", snap.Load.Load1 > t.Load, fmt.Sprintf("%.2f", snap.Load.Load1))
	}
	e.checkTargetContainers(ctx, client)
	e.checkTargetServices(ctx, client)
}

func (e *Engine) checkTargetContainers(ctx context.Context, client target.Client) {
	if !client.Capabilities().Docker {
		return
	}
	containers, err := client.Containers(ctx, true)
	if err != nil {
		e.log.Warn("alert docker list failed", "host", client.ID(), "err", err)
		return
	}
	current := make(map[string]bool, len(containers))
	for _, c := range containers {
		name := c.Name()
		current[name] = true
		if len(e.watchSet) > 0 && !e.watchSet[name] {
			continue
		}
		down := c.State == "exited" || c.State == "dead"
		e.checkHost(ctx, client.ID(), "container:"+name, client.Name()+" Container "+name, down, c.Status)
	}
	e.mu.Lock()
	previous := e.seenContainers[client.ID()]
	e.seenContainers[client.ID()] = current
	e.mu.Unlock()
	if len(e.watchSet) > 0 {
		previous = e.watchSet
	}
	for name := range previous {
		if !current[name] {
			e.checkHost(ctx, client.ID(), "container:"+name, client.Name()+" Container "+name, true, "missing")
		}
	}
}

func (e *Engine) checkTargetServices(ctx context.Context, client target.Client) {
	if !e.cfg.SystemdEnabled || !client.Capabilities().Services || len(e.serviceWatch) == 0 {
		return
	}
	units, err := client.Services(ctx)
	if err != nil {
		e.log.Debug("alert service list failed", "host", client.ID(), "err", err)
		return
	}
	seen := make(map[string]bool, len(units))
	for _, unit := range units {
		seen[unit.Name] = true
		if len(e.serviceWatch) > 0 && !e.serviceWatch[unit.Name] && !e.serviceWatch[strings.TrimSuffix(unit.Name, ".service")] {
			continue
		}
		e.checkHost(ctx, client.ID(), "service:"+unit.Name, client.Name()+" Service "+unit.Name, unit.Active != "active", unit.Active+"/"+unit.Sub)
	}
	for name := range e.serviceWatch {
		unit := name
		if !strings.Contains(unit, ".") {
			unit += ".service"
		}
		if !seen[unit] {
			e.checkHost(ctx, client.ID(), "service:"+unit, client.Name()+" Service "+unit, true, "missing")
		}
	}
}

func (e *Engine) checkContainers(ctx context.Context) {
	if !e.cfg.DockerEnabled || e.docker == nil {
		return
	}
	containers, err := e.docker.List(ctx, true)
	if err != nil {
		e.log.Warn("alert docker list failed", "err", err)
		return
	}
	for _, c := range containers {
		name := c.Name()
		if len(e.watchSet) > 0 && !e.watchSet[name] {
			continue
		}
		down := c.State == "exited" || c.State == "dead"
		e.check(ctx, "container:"+name, "Container "+name, down, c.Status)
	}
}

// check reconciles a single rule against its current firing status.
func (e *Engine) check(ctx context.Context, key, title string, firing bool, detail string) {
	e.checkHost(ctx, "", key, title, firing, detail)
}

func (e *Engine) checkHost(ctx context.Context, hostID, key, title string, firing bool, detail string) {
	now := time.Now()
	stateKey := key
	if hostID != "" {
		stateKey = hostID + "/" + key
	}

	e.mu.Lock()
	st, ok := e.states[stateKey]
	if !ok {
		st = &RuleState{HostID: hostID, Key: key, Title: title, Since: now}
		e.states[stateKey] = st
	}
	st.Title = title
	st.Detail = detail

	var sendAlert, sendRecovered bool
	switch {
	case firing && !st.Active:
		st.Active = true
		st.Since = now
		st.LastAlert = now
		sendAlert = true
	case firing && st.Active:
		if now.Sub(st.LastAlert) >= e.cfg.Cooldown {
			st.LastAlert = now
			sendAlert = true
		}
	case !firing && st.Active:
		st.Active = false
		st.Since = now
		sendRecovered = true
	}
	e.mu.Unlock()

	if sendAlert {
		e.push(ctx, fmt.Sprintf("🔴 <b>Alert: %s</b>\n%s", esc(title), esc(detail)))
		e.log.Warn("alert firing", "host", hostID, "rule", key, "detail", detail)
	}
	if sendRecovered {
		e.push(ctx, fmt.Sprintf("✅ <b>Recovered: %s</b>\n%s", esc(title), esc(detail)))
		e.log.Info("alert recovered", "host", hostID, "rule", key, "detail", detail)
	}
}

func (e *Engine) push(ctx context.Context, text string) {
	if err := e.notify(ctx, text); err != nil {
		e.log.Error("alert notify failed", "err", err)
	}
}
