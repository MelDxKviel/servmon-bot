package bot

import (
	"context"
	"log/slog"
	"strings"

	"servmon-bot/internal/alerts"
	"servmon-bot/internal/config"
	"servmon-bot/internal/docker"
	"servmon-bot/internal/executor"
	"servmon-bot/internal/system"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
	tu "github.com/mymmrac/telego/telegoutil"
)

// telegramMaxMessage is Telegram's hard limit on message length.
const telegramMaxMessage = 4096

// Handlers carries the dependencies every handler needs.
type Handlers struct {
	cfg    *config.Config
	log    *slog.Logger
	sys    *system.Collector
	docker *docker.Client
	exec   *executor.Executor
	engine *alerts.Engine
}

// --- low level reply helpers -------------------------------------------------

func (h *Handlers) send(ctx *th.Context, chatID int64, text string, kb *telego.InlineKeyboardMarkup) error {
	msg := tu.Message(tu.ID(chatID), text).WithParseMode(telego.ModeHTML)
	if kb != nil {
		msg = msg.WithReplyMarkup(kb)
	}
	_, err := ctx.Bot().SendMessage(ctx, msg)
	if err != nil {
		h.log.Error("send message", "err", err, "chat", chatID)
	}
	return err
}

func (h *Handlers) edit(ctx *th.Context, chatID int64, msgID int, text string, kb *telego.InlineKeyboardMarkup) error {
	params := tu.EditMessageText(tu.ID(chatID), msgID, text).WithParseMode(telego.ModeHTML)
	if kb != nil {
		params = params.WithReplyMarkup(kb)
	}
	_, err := ctx.Bot().EditMessageText(ctx, params)
	return err
}

func (h *Handlers) answer(ctx *th.Context, queryID, text string) {
	q := tu.CallbackQuery(queryID)
	if text != "" {
		q = q.WithText(text)
	}
	_ = ctx.Bot().AnswerCallbackQuery(ctx, q)
}

// --- section rendering -------------------------------------------------------

// renderSection produces the text and keyboard for a refreshable section.
func (h *Handlers) renderSection(ctx context.Context, section string) (string, *telego.InlineKeyboardMarkup) {
	switch section {
	case "status":
		snap, err := h.sys.Collect(ctx)
		if err != nil {
			return "⚠️ Failed to collect metrics", refreshKeyboard("status")
		}
		return RenderDashboard(snap), refreshKeyboard("status")
	case "cpu":
		snap, _ := h.sys.Collect(ctx)
		per, _ := h.sys.PerCorePercent(ctx)
		return RenderCPU(snap, per), refreshKeyboard("cpu")
	case "mem":
		snap, _ := h.sys.Collect(ctx)
		return RenderMem(snap), refreshKeyboard("mem")
	case "disk":
		return RenderDisk(h.sys.Disks(ctx)), refreshKeyboard("disk")
	case "net":
		nics, _ := h.sys.Net(ctx)
		return RenderNet(nics), refreshKeyboard("net")
	case "uptime":
		snap, _ := h.sys.Collect(ctx)
		return RenderUptime(snap.Host), refreshKeyboard("uptime")
	case "top":
		procs, _ := h.sys.TopProcesses(ctx, 10, system.SortByCPU)
		return RenderTop(procs, system.SortByCPU), topKeyboard()
	case "alerts":
		return h.renderAlerts(), refreshKeyboard("alerts")
	default:
		return h.helpText(), mainMenuKeyboard(h.cfg.DockerEnabled)
	}
}

// --- command handlers --------------------------------------------------------

func (h *Handlers) helpText() string {
	var b strings.Builder
	b.WriteString("<b>🤖 ServMon</b> — server monitor\n\n")
	b.WriteString("<b>System</b>\n")
	b.WriteString("/status — overview dashboard\n")
	b.WriteString("/cpu /mem /disk /net /top /uptime\n\n")
	if h.cfg.DockerEnabled {
		b.WriteString("<b>Docker</b>\n")
		b.WriteString("/docker — containers &amp; actions\n")
		b.WriteString("/logs &lt;name&gt; [lines] — container logs\n\n")
	}
	if h.cfg.ExecEnabled {
		b.WriteString("<b>Shell</b>\n")
		b.WriteString("/exec &lt;command&gt; — run a command\n\n")
	}
	b.WriteString("<b>Alerts</b>\n")
	b.WriteString("/alerts — thresholds &amp; state\n")
	return b.String()
}

// Start handles /start and /help.
func (h *Handlers) Start(ctx *th.Context, msg telego.Message) error {
	return h.send(ctx, msg.Chat.ID, h.helpText(), mainMenuKeyboard(h.cfg.DockerEnabled))
}

// Unknown handles any other command.
func (h *Handlers) Unknown(ctx *th.Context, msg telego.Message) error {
	return h.send(ctx, msg.Chat.ID, "Unknown command. Try /help", nil)
}

// Status handles /status.
func (h *Handlers) Status(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, "status")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// CPU handles /cpu.
func (h *Handlers) CPU(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, "cpu")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Mem handles /mem.
func (h *Handlers) Mem(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, "mem")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Disk handles /disk.
func (h *Handlers) Disk(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, "disk")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Net handles /net.
func (h *Handlers) Net(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, "net")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Top handles /top.
func (h *Handlers) Top(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, "top")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Uptime handles /uptime.
func (h *Handlers) Uptime(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, "uptime")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Alerts handles /alerts.
func (h *Handlers) Alerts(ctx *th.Context, msg telego.Message) error {
	return h.send(ctx, msg.Chat.ID, h.renderAlerts(), refreshKeyboard("alerts"))
}

func (h *Handlers) renderAlerts() string {
	return RenderAlerts(h.cfg, h.engine.States())
}

// --- callback dispatch -------------------------------------------------------

// OnCallback routes all inline button presses.
func (h *Handlers) OnCallback(ctx *th.Context, q telego.CallbackQuery) error {
	chatID, msgID, ok := messageRef(q)
	if !ok {
		h.answer(ctx, q.ID, "Message is no longer available")
		return nil
	}
	data := q.Data

	switch {
	case strings.HasPrefix(data, cbMenu):
		section := strings.TrimPrefix(data, cbMenu)
		if section == "home" {
			h.answer(ctx, q.ID, "")
			return h.edit(ctx, chatID, msgID, h.helpText(), mainMenuKeyboard(h.cfg.DockerEnabled))
		}
		if section == "docker" {
			return h.dockerCallbackList(ctx, q, chatID, msgID)
		}
		h.answer(ctx, q.ID, "")
		text, kb := h.renderSection(ctx, section)
		return h.edit(ctx, chatID, msgID, text, kb)

	case strings.HasPrefix(data, cbRefresh):
		section := strings.TrimPrefix(data, cbRefresh)
		h.answer(ctx, q.ID, "🔄")
		text, kb := h.renderSection(ctx, section)
		return h.edit(ctx, chatID, msgID, text, kb)

	case strings.HasPrefix(data, cbTop):
		by := system.SortByCPU
		if strings.TrimPrefix(data, cbTop) == "mem" {
			by = system.SortByMem
		}
		h.answer(ctx, q.ID, "")
		procs, _ := h.sys.TopProcesses(ctx, 10, by)
		return h.edit(ctx, chatID, msgID, RenderTop(procs, by), topKeyboard())

	case data == cbDockerList:
		return h.dockerCallbackList(ctx, q, chatID, msgID)

	case strings.HasPrefix(data, cbDockerAct):
		return h.dockerCallbackAction(ctx, q, chatID, msgID, strings.TrimPrefix(data, cbDockerAct))

	default:
		h.answer(ctx, q.ID, "")
		return nil
	}
}

// messageRef extracts chat ID and message ID from a callback's message.
func messageRef(q telego.CallbackQuery) (int64, int, bool) {
	if q.Message == nil {
		return 0, 0, false
	}
	return q.Message.GetChat().ID, q.Message.GetMessageID(), true
}
