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
	"servmon-bot/internal/system"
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
	DockerEnabled   bool
}

// Engine periodically evaluates rules and notifies on threshold breaches.
type Engine struct {
	cfg      Config
	thr      thresholds
	sys      *system.Collector
	docker   *docker.Client
	notify   Notifier
	log      *slog.Logger
	watchSet map[string]bool

	mu     sync.Mutex
	states map[string]*RuleState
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
		cfg:      cfg,
		thr:      thresholds{cpu: cfg.CPUThreshold, mem: cfg.MemThreshold, disk: cfg.DiskThreshold, load: cfg.LoadThreshold},
		sys:      sys,
		docker:   dock,
		notify:   notify,
		log:      log,
		watchSet: watch,
		states:   make(map[string]*RuleState),
	}
}

// Run evaluates rules every PollInterval until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) {
	if e.cfg.PollInterval <= 0 {
		e.cfg.PollInterval = time.Minute
	}
	ticker := time.NewTicker(e.cfg.PollInterval)
	defer ticker.Stop()

	e.log.Info("alert engine started", "interval", e.cfg.PollInterval.String())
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

// evaluate gathers metrics once and reconciles every rule.
func (e *Engine) evaluate(ctx context.Context) {
	snap, err := e.sys.Collect(ctx)
	if err != nil {
		e.log.Error("alert collect failed", "err", err)
		return
	}

	e.check(ctx, "cpu", "CPU", snap.CPUPercent > e.thr.cpu, fmt.Sprintf("%.0f%%", snap.CPUPercent))
	e.check(ctx, "mem", "Memory", snap.Mem.Percent > e.thr.mem, fmt.Sprintf("%.0f%%", snap.Mem.Percent))
	for _, d := range snap.Disks {
		e.check(ctx, "disk:"+d.Mountpoint, "Disk "+d.Mountpoint,
			d.Percent > e.thr.disk, fmt.Sprintf("%.0f%%", d.Percent))
	}
	if e.thr.load > 0 {
		e.check(ctx, "load", "Load (1m)", snap.Load.Load1 > e.thr.load,
			fmt.Sprintf("%.2f", snap.Load.Load1))
	}

	e.checkContainers(ctx)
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
	now := time.Now()

	e.mu.Lock()
	st, ok := e.states[key]
	if !ok {
		st = &RuleState{Key: key, Title: title, Since: now}
		e.states[key] = st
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
		e.log.Warn("alert firing", "rule", key, "detail", detail)
	}
	if sendRecovered {
		e.push(ctx, fmt.Sprintf("✅ <b>Recovered: %s</b>\n%s", esc(title), esc(detail)))
		e.log.Info("alert recovered", "rule", key, "detail", detail)
	}
}

func (e *Engine) push(ctx context.Context, text string) {
	if err := e.notify(ctx, text); err != nil {
		e.log.Error("alert notify failed", "err", err)
	}
}
