// Package bot wires the Telegram bot: long polling, routing, middleware and handlers.
package bot

import (
	"context"
	"fmt"
	"log/slog"

	"servmon-bot/internal/alerts"
	"servmon-bot/internal/config"
	"servmon-bot/internal/docker"
	"servmon-bot/internal/executor"
	"servmon-bot/internal/system"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
)

// App is the running bot application.
type App struct {
	cfg *config.Config
	log *slog.Logger
	bot *telego.Bot
	bh  *th.BotHandler
	h   *Handlers
}

// New constructs the bot, its handlers and routing. The *telego.Bot is created
// here so callers can reuse it (e.g. as the alert notifier).
func New(
	cfg *config.Config,
	log *slog.Logger,
	bot *telego.Bot,
	sys *system.Collector,
	dock *docker.Client,
	exec *executor.Executor,
	engine *alerts.Engine,
) *App {
	h := &Handlers{
		cfg:    cfg,
		log:    log,
		sys:    sys,
		docker: dock,
		exec:   exec,
		engine: engine,
	}
	return &App{cfg: cfg, log: log, bot: bot, h: h}
}

// Run starts long polling and blocks until ctx is cancelled.
func (a *App) Run(ctx context.Context) error {
	updates, err := a.bot.UpdatesViaLongPolling(ctx, nil)
	if err != nil {
		return fmt.Errorf("start long polling: %w", err)
	}

	bh, err := th.NewBotHandler(a.bot, updates)
	if err != nil {
		return fmt.Errorf("create bot handler: %w", err)
	}
	a.bh = bh
	defer func() { _ = bh.Stop() }()

	a.registerMiddleware()
	a.registerRoutes()

	a.log.Info("bot started", "admins", len(a.cfg.AdminIDs), "docker", a.cfg.DockerEnabled, "exec", a.cfg.ExecEnabled)

	errCh := make(chan error, 1)
	go func() { errCh <- bh.Start() }()

	select {
	case <-ctx.Done():
		a.log.Info("shutting down bot")
		return nil
	case err := <-errCh:
		return err
	}
}
