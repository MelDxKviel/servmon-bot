// Command servmon is a lightweight Telegram bot for monitoring a single server.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"servmon-bot/internal/alerts"
	"servmon-bot/internal/bot"
	"servmon-bot/internal/config"
	"servmon-bot/internal/docker"
	"servmon-bot/internal/executor"
	"servmon-bot/internal/system"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cfg, err := config.Load()
	if err != nil {
		// Logger not yet configured; use a basic one for the fatal error.
		slog.New(slog.NewTextHandler(os.Stderr, nil)).Error("config error", "err", err)
		os.Exit(1)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.SlogLevel()}))
	slog.SetDefault(log)
	log.Info("starting servmon", "version", version)

	if cfg.ExecEnabled {
		log.Warn("EXEC_ENABLED is true: /exec lets admins run arbitrary shell commands on this host")
	}

	// Root context cancelled on SIGINT/SIGTERM for graceful shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	tgBot, err := telego.NewBot(cfg.BotToken)
	if err != nil {
		log.Error("create telegram bot", "err", err)
		os.Exit(1)
	}

	sys := system.New()

	var dock *docker.Client
	if cfg.DockerEnabled {
		dock = docker.New(cfg.DockerSocket, cfg.DockerAPIVersion)
		if err := dock.Ping(ctx); err != nil {
			log.Warn("docker not reachable; docker features may fail", "err", err, "socket", cfg.DockerSocket)
		}
	}

	exec := executor.New(executor.Config{
		Enabled:   cfg.ExecEnabled,
		Shell:     cfg.ExecShell,
		Timeout:   cfg.ExecTimeout,
		Allowlist: cfg.ExecAllowlist,
		MaxOutput: cfg.ExecMaxOutput,
	})

	// Alert notifier sends HTML messages to the configured chat.
	notify := func(ctx context.Context, text string) error {
		_, err := tgBot.SendMessage(ctx, tu.Message(tu.ID(cfg.AlertChatID), text).
			WithParseMode(telego.ModeHTML))
		return err
	}

	engine := alerts.New(alerts.Config{
		PollInterval:    cfg.PollInterval,
		CPUThreshold:    cfg.CPUThreshold,
		MemThreshold:    cfg.MemThreshold,
		DiskThreshold:   cfg.DiskThreshold,
		LoadThreshold:   cfg.LoadThreshold,
		Cooldown:        cfg.AlertCooldown,
		WatchContainers: cfg.WatchContainers,
		DockerEnabled:   cfg.DockerEnabled,
	}, sys, dock, notify, log)

	go engine.Run(ctx)

	app := bot.New(cfg, log, tgBot, sys, dock, exec, engine)
	if err := app.Run(ctx); err != nil {
		log.Error("bot exited with error", "err", err)
		os.Exit(1)
	}
	log.Info("servmon stopped")
}
