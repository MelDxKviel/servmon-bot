// Command servmon runs as a standalone Telegram monitor, multi-host hub, or agent.
package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"servmon-bot/internal/alerts"
	"servmon-bot/internal/bot"
	"servmon-bot/internal/checks"
	"servmon-bot/internal/config"
	"servmon-bot/internal/docker"
	"servmon-bot/internal/executor"
	"servmon-bot/internal/history"
	"servmon-bot/internal/service"
	"servmon-bot/internal/settings"
	"servmon-bot/internal/system"
	"servmon-bot/internal/target"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

var version = "dev"

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stderr, nil)).Error("config error", "err", err)
		os.Exit(1)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.SlogLevel()}))
	slog.SetDefault(log)
	log.Info("starting servmon", "version", version, "role", cfg.Role)
	if cfg.ExecEnabled {
		log.Warn("EXEC_ENABLED is true: authenticated admins/agents can run shell commands")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	local := buildLocal(ctx, cfg, log)
	if cfg.Role == "agent" {
		if err := runAgent(ctx, cfg, local, log); err != nil {
			log.Error("agent exited", "err", err)
			os.Exit(1)
		}
		return
	}

	registry, err := buildRegistry(ctx, cfg, local, log)
	if err != nil {
		log.Error("configure hosts", "err", err)
		os.Exit(1)
	}
	defaults := settings.Thresholds{CPU: cfg.CPUThreshold, Mem: cfg.MemThreshold, Disk: cfg.DiskThreshold, Load: cfg.LoadThreshold}
	settingsStore, err := settings.Open(cfg.SettingsFile, defaults)
	if err != nil {
		log.Error("open settings", "err", err)
		os.Exit(1)
	}

	var historyStore *history.Store
	if cfg.HistoryEnabled {
		historyStore, err = history.Open(cfg.HistoryDB)
		if err != nil {
			log.Error("open history", "err", err)
			os.Exit(1)
		}
		defer historyStore.Close()
		go recordHistory(ctx, historyStore, registry, cfg.HistoryInterval, cfg.HistoryRetention, log)
	}

	tgBot, err := telego.NewBot(cfg.BotToken)
	if err != nil {
		log.Error("create telegram bot", "err", err)
		os.Exit(1)
	}
	notify := func(ctx context.Context, text string) error {
		_, err := tgBot.SendMessage(ctx, tu.Message(tu.ID(cfg.AlertChatID), text).WithParseMode(telego.ModeHTML))
		return err
	}
	engine := alerts.NewMulti(alerts.Config{
		PollInterval: cfg.PollInterval, CPUThreshold: cfg.CPUThreshold, MemThreshold: cfg.MemThreshold,
		DiskThreshold: cfg.DiskThreshold, LoadThreshold: cfg.LoadThreshold, Cooldown: cfg.AlertCooldown,
		WatchContainers: cfg.WatchContainers, WatchServices: cfg.WatchServices,
		DockerEnabled: cfg.DockerEnabled, SystemdEnabled: cfg.SystemdEnabled,
	}, registry, settingsStore, notify, log)
	go engine.Run(ctx)
	if cfg.ChecksEnabled {
		go runScheduledChecks(ctx, registry, cfg.CheckInterval, notify, log)
	}

	app := bot.New(cfg, log, tgBot, registry, historyStore, settingsStore, engine)
	if err := app.Run(ctx); err != nil {
		log.Error("bot exited with error", "err", err)
		os.Exit(1)
	}
	log.Info("servmon stopped")
}

func buildLocal(ctx context.Context, cfg *config.Config, log *slog.Logger) *target.Local {
	sys := system.New()
	var dock *docker.Client
	if cfg.DockerEnabled {
		dock = docker.New(cfg.DockerSocket, cfg.DockerAPIVersion)
		if err := dock.Ping(ctx); err != nil {
			log.Warn("docker not reachable", "err", err, "socket", cfg.DockerSocket)
		}
	}
	ex := executor.New(executor.Config{Enabled: cfg.ExecEnabled, Shell: cfg.ExecShell, Timeout: cfg.ExecTimeout, Allowlist: cfg.ExecAllowlist, MaxOutput: cfg.ExecMaxOutput, MaxFileOutput: cfg.ExecMaxFileOutput})
	servicesEnabled := cfg.SystemdEnabled && runtime.GOOS == "linux"
	serviceManager := service.New(servicesEnabled, cfg.ServiceControlEnabled, cfg.WatchServices)
	checker := checks.New(cfg.ChecksEnabled, cfg.ExecShell, cfg.PackageCheckCommand, cfg.DiskFreeMinGB)
	name := cfg.NodeName
	if name == "" {
		name, _ = os.Hostname()
	}
	caps := target.Capabilities{Docker: cfg.DockerEnabled, Exec: cfg.ExecEnabled, Services: servicesEnabled, ServiceControl: servicesEnabled && cfg.ServiceControlEnabled, Checks: cfg.ChecksEnabled}
	return target.NewLocal(cfg.NodeID, name, sys, dock, ex, serviceManager, checker, caps)
}

func buildRegistry(ctx context.Context, cfg *config.Config, local *target.Local, log *slog.Logger) (*target.Registry, error) {
	if cfg.Role == "standalone" {
		return target.NewRegistry(local)
	}
	configs, err := target.LoadRemoteConfigs(cfg.HostsFile)
	if err != nil {
		return nil, err
	}
	clients := make([]target.Client, 0, len(configs)+1)
	if cfg.HubIncludeLocal {
		clients = append(clients, local)
	}
	for _, remoteCfg := range configs {
		remote, err := target.NewRemote(remoteCfg, cfg.AgentRequestTimeout)
		if err != nil {
			return nil, err
		}
		if err := remote.Ping(ctx); err != nil {
			log.Warn("agent unavailable at startup", "host", remote.ID(), "err", err)
		}
		clients = append(clients, remote)
	}
	return target.NewRegistry(clients...)
}

func runAgent(ctx context.Context, cfg *config.Config, local target.Client, log *slog.Logger) error {
	server := &http.Server{Addr: cfg.AgentListen, Handler: target.Handler(local, cfg.AgentToken, log), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	errs := make(chan error, 1)
	go func() {
		var err error
		if cfg.AgentTLSCert != "" {
			err = server.ListenAndServeTLS(cfg.AgentTLSCert, cfg.AgentTLSKey)
		} else {
			err = server.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			errs <- err
		}
	}()
	log.Info("agent API started", "listen", cfg.AgentListen, "tls", cfg.AgentTLSCert != "")
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-errs:
		return err
	}
}

func recordHistory(ctx context.Context, store *history.Store, registry *target.Registry, interval, retention time.Duration, log *slog.Logger) {
	record := func() {
		var wg sync.WaitGroup
		for _, client := range registry.All() {
			wg.Add(1)
			go func(client target.Client) {
				defer wg.Done()
				snap, err := client.Snapshot(ctx)
				if err != nil {
					log.Debug("history snapshot failed", "host", client.ID(), "err", err)
					return
				}
				if err := store.Record(ctx, client.ID(), snap); err != nil {
					log.Warn("history record failed", "host", client.ID(), "err", err)
				}
			}(client)
		}
		wg.Wait()
		if err := store.Prune(ctx, retention); err != nil {
			log.Warn("history prune failed", "err", err)
		}
	}
	record()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			record()
		}
	}
}

func runScheduledChecks(ctx context.Context, registry *target.Registry, interval time.Duration, notify alerts.Notifier, log *slog.Logger) {
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var wg sync.WaitGroup
			for _, client := range registry.All() {
				if !client.Capabilities().Checks {
					continue
				}
				wg.Add(1)
				go func(client target.Client) {
					defer wg.Done()
					result, err := client.RunChecks(ctx)
					if err != nil {
						log.Warn("scheduled check failed", "host", client.ID(), "err", err)
						return
					}
					if result.Healthy() {
						return
					}
					var details []string
					if result.PackageUpdates > 0 {
						details = append(details, fmt.Sprintf("package updates: %d", result.PackageUpdates))
					}
					for _, d := range result.LowDisks {
						details = append(details, fmt.Sprintf("%s: %.1f GiB free", d.Mountpoint, float64(d.FreeBytes)/(1<<30)))
					}
					if result.PackageError != "" {
						details = append(details, "package check: "+result.PackageError)
					}
					text := fmt.Sprintf("🧰 <b>%s maintenance check</b>\n%s", html.EscapeString(client.Name()), html.EscapeString(strings.Join(details, "\n")))
					if err := notify(ctx, text); err != nil {
						log.Warn("scheduled check notify failed", "host", client.ID(), "err", err)
					}
				}(client)
			}
			wg.Wait()
		}
	}
}
