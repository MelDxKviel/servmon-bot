// Package bot wires Telegram delivery, routing, middleware and handlers.
package bot

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"servmon-bot/internal/alerts"
	"servmon-bot/internal/config"
	"servmon-bot/internal/history"
	"servmon-bot/internal/settings"
	"servmon-bot/internal/target"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
	tu "github.com/mymmrac/telego/telegoutil"
)

// App is the running bot application.
type App struct {
	cfg *config.Config
	log *slog.Logger
	bot *telego.Bot
	bh  *th.BotHandler
	h   *Handlers
}

// New constructs the Telegram application around an existing telego client.
func New(
	cfg *config.Config,
	log *slog.Logger,
	bot *telego.Bot,
	targets *target.Registry,
	historyStore *history.Store,
	settingsStore *settings.Store,
	engine *alerts.Engine,
) *App {
	h := &Handlers{
		cfg: cfg, log: log, targets: targets, history: historyStore,
		settings: settingsStore, engine: engine,
		selected: make(map[int64]string), pendingExec: make(map[string]pendingCommand),
	}
	return &App{cfg: cfg, log: log, bot: bot, h: h}
}

// Run starts long polling or a webhook server and blocks until ctx is cancelled.
func (a *App) Run(ctx context.Context) error {
	updates, webhookServer, webhookErrs, err := a.updates(ctx)
	if err != nil {
		return err
	}
	if webhookServer != nil {
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = webhookServer.Shutdown(shutdownCtx)
		}()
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
	case err := <-webhookErrs:
		return err
	}
}

func (a *App) updates(ctx context.Context) (<-chan telego.Update, *http.Server, <-chan error, error) {
	emptyErrs := make(chan error)
	if a.cfg.TelegramMode != "webhook" {
		if err := a.bot.DeleteWebhook(ctx, nil); err != nil {
			return nil, nil, emptyErrs, fmt.Errorf("delete previous webhook: %w", err)
		}
		updates, err := a.bot.UpdatesViaLongPolling(ctx, nil)
		if err != nil {
			return nil, nil, emptyErrs, fmt.Errorf("start long polling: %w", err)
		}
		return updates, nil, emptyErrs, nil
	}

	mux := http.NewServeMux()
	register := func(handler telego.WebhookHandler) error {
		mux.HandleFunc(a.cfg.WebhookPath, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if subtleSecret(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"), a.cfg.WebhookSecret) == false {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if err := handler(context.WithoutCancel(r.Context()), body); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
		return nil
	}
	params := tu.Webhook(a.cfg.WebhookURL).WithSecretToken(a.cfg.WebhookSecret)
	updates, err := a.bot.UpdatesViaWebhook(ctx, register, telego.WithWebhookSet(ctx, params))
	if err != nil {
		return nil, nil, emptyErrs, fmt.Errorf("start webhook: %w", err)
	}
	server := &http.Server{Addr: a.cfg.WebhookListen, Handler: mux, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	errs := make(chan error, 1)
	go func() {
		var err error
		if a.cfg.WebhookTLSCert != "" {
			err = server.ListenAndServeTLS(a.cfg.WebhookTLSCert, a.cfg.WebhookTLSKey)
		} else {
			err = server.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			errs <- fmt.Errorf("webhook server: %w", err)
		}
	}()
	a.log.Info("telegram webhook started", "listen", a.cfg.WebhookListen, "path", a.cfg.WebhookPath)
	return updates, server, errs, nil
}

func subtleSecret(got, want string) bool {
	if got == "" || want == "" || len(got) != len(want) {
		return false
	}
	var diff byte
	for i := range got {
		diff |= got[i] ^ want[i]
	}
	return diff == 0 && !strings.ContainsAny(want, "\r\n")
}
