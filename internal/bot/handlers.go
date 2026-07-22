package bot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"servmon-bot/internal/alerts"
	"servmon-bot/internal/config"
	"servmon-bot/internal/history"
	"servmon-bot/internal/settings"
	"servmon-bot/internal/system"
	"servmon-bot/internal/target"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
	tu "github.com/mymmrac/telego/telegoutil"
)

// telegramMaxMessage is Telegram's hard limit on message length.
const telegramMaxMessage = 4096

// Handlers carries the dependencies every handler needs.
type Handlers struct {
	cfg      *config.Config
	log      *slog.Logger
	targets  *target.Registry
	history  *history.Store
	settings *settings.Store
	engine   *alerts.Engine

	mu          sync.Mutex
	selected    map[int64]string
	pendingExec map[string]pendingCommand
}

type pendingCommand struct {
	UserID  int64
	HostID  string
	Command string
	Expires time.Time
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

func (h *Handlers) targetFor(userID int64) target.Client {
	h.mu.Lock()
	id := h.selected[userID]
	h.mu.Unlock()
	if client, ok := h.targets.Get(id); ok {
		return client
	}
	return h.targets.Default()
}

func (h *Handlers) selectTarget(userID int64, id string) (target.Client, bool) {
	client, ok := h.targets.Get(id)
	if !ok {
		return nil, false
	}
	h.mu.Lock()
	h.selected[userID] = id
	h.mu.Unlock()
	return client, true
}

func hostHeader(client interface {
	ID() string
	Name() string
}) string {
	return fmt.Sprintf("🏷 <b>%s</b> <code>%s</code>\n", esc(client.Name()), esc(client.ID()))
}

func (h *Handlers) menuKeyboard(userID int64) *telego.InlineKeyboardMarkup {
	return mainMenuKeyboard(h.targetFor(userID).Capabilities(), h.targets.Len() > 1, h.history != nil)
}

func (h *Handlers) renderSection(ctx context.Context, userID int64, section string) (string, *telego.InlineKeyboardMarkup) {
	client := h.targetFor(userID)
	header := hostHeader(client)
	switch section {
	case "status":
		snap, err := client.Snapshot(ctx)
		if err != nil {
			return header + "⚠️ Failed to collect metrics: " + esc(err.Error()), refreshKeyboard("status")
		}
		return header + RenderDashboard(snap), refreshKeyboard("status")
	case "cpu":
		snap, err := client.Snapshot(ctx)
		if err != nil {
			return header + "⚠️ " + esc(err.Error()), refreshKeyboard("cpu")
		}
		per, _ := client.PerCorePercent(ctx)
		return header + RenderCPU(snap, per), refreshKeyboard("cpu")
	case "mem":
		snap, err := client.Snapshot(ctx)
		if err != nil {
			return header + "⚠️ " + esc(err.Error()), refreshKeyboard("mem")
		}
		return header + RenderMem(snap), refreshKeyboard("mem")
	case "disk":
		snap, err := client.Snapshot(ctx)
		if err != nil {
			return header + "⚠️ " + esc(err.Error()), refreshKeyboard("disk")
		}
		return header + RenderDisk(snap.Disks), refreshKeyboard("disk")
	case "net":
		nics, err := client.Net(ctx)
		if err != nil {
			return header + "⚠️ " + esc(err.Error()), refreshKeyboard("net")
		}
		return header + RenderNet(nics), refreshKeyboard("net")
	case "uptime":
		snap, err := client.Snapshot(ctx)
		if err != nil {
			return header + "⚠️ " + esc(err.Error()), refreshKeyboard("uptime")
		}
		return header + RenderUptime(snap.Host), refreshKeyboard("uptime")
	case "top":
		procs, err := client.TopProcesses(ctx, 10, 0)
		if err != nil {
			return header + "⚠️ " + esc(err.Error()), topKeyboard()
		}
		return header + RenderTop(procs, 0), topKeyboard()
	case "alerts":
		return h.renderAlerts(userID), refreshKeyboard("alerts")
	case "services":
		if !client.Capabilities().Services {
			return header + "systemd monitoring is disabled or unavailable", refreshKeyboard("services")
		}
		units, err := client.Services(ctx)
		if err != nil {
			return header + "⚠️ " + esc(err.Error()), refreshKeyboard("services")
		}
		return header + renderServices(units), refreshKeyboard("services")
	case "charthelp":
		return header + "<b>📈 Metric history</b>\n<code>/chart [cpu|mem|disk|load] [duration]</code>\nExample: <code>/chart cpu 24h</code>", refreshKeyboard("status")
	default:
		return h.helpText(userID), h.menuKeyboard(userID)
	}
}

// --- command handlers --------------------------------------------------------

func (h *Handlers) helpText(userID int64) string {
	client := h.targetFor(userID)
	caps := client.Capabilities()
	var b strings.Builder
	b.WriteString("<b>🤖 ServMon</b> — server monitor\n\n")
	b.WriteString(hostHeader(client) + "\n")
	if h.targets.Len() > 1 {
		b.WriteString("/hosts /host &lt;id&gt; — select host\n")
	}
	b.WriteString("<b>System</b>\n")
	b.WriteString("/status — overview dashboard\n")
	b.WriteString("/cpu /mem /disk /net /top /uptime\n\n")
	if caps.Docker {
		b.WriteString("<b>Docker</b>\n")
		b.WriteString("/docker — containers &amp; actions\n")
		b.WriteString("/logs &lt;name&gt; [lines] — container logs\n\n")
	}
	if caps.Exec {
		b.WriteString("<b>Shell</b>\n")
		b.WriteString("/exec &lt;command&gt; — run a command\n\n")
	}
	b.WriteString("<b>Alerts</b>\n")
	b.WriteString("/alerts /threshold &lt;metric&gt; &lt;value&gt;\n")
	if h.history != nil {
		b.WriteString("/chart [cpu|mem|disk|load] [duration]\n")
	}
	if caps.Services {
		b.WriteString("/services — systemd units\n")
	}
	if caps.Checks {
		b.WriteString("/checks — package and free-space checks\n")
	}
	return b.String()
}

// Start handles /start and /help.
func (h *Handlers) Start(ctx *th.Context, msg telego.Message) error {
	return h.send(ctx, msg.Chat.ID, h.helpText(msg.From.ID), h.menuKeyboard(msg.From.ID))
}

// Unknown handles any other command.
func (h *Handlers) Unknown(ctx *th.Context, msg telego.Message) error {
	return h.send(ctx, msg.Chat.ID, "Unknown command. Try /help", nil)
}

// Status handles /status.
func (h *Handlers) Status(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, msg.From.ID, "status")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// CPU handles /cpu.
func (h *Handlers) CPU(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, msg.From.ID, "cpu")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Mem handles /mem.
func (h *Handlers) Mem(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, msg.From.ID, "mem")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Disk handles /disk.
func (h *Handlers) Disk(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, msg.From.ID, "disk")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Net handles /net.
func (h *Handlers) Net(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, msg.From.ID, "net")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Top handles /top.
func (h *Handlers) Top(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, msg.From.ID, "top")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Uptime handles /uptime.
func (h *Handlers) Uptime(ctx *th.Context, msg telego.Message) error {
	text, kb := h.renderSection(ctx, msg.From.ID, "uptime")
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// Alerts handles /alerts.
func (h *Handlers) Alerts(ctx *th.Context, msg telego.Message) error {
	return h.send(ctx, msg.Chat.ID, h.renderAlerts(msg.From.ID), refreshKeyboard("alerts"))
}

func (h *Handlers) renderAlerts(userID int64) string {
	client := h.targetFor(userID)
	return hostHeader(client) + RenderAlerts(h.cfg, h.settings.ForHost(client.ID()), h.engine.StatesFor(client.ID()))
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
			return h.edit(ctx, chatID, msgID, h.helpText(q.From.ID), h.menuKeyboard(q.From.ID))
		}
		if section == "docker" {
			return h.dockerCallbackList(ctx, q, chatID, msgID, h.targetFor(q.From.ID).ID(), 0)
		}
		if section == "hosts" {
			h.answer(ctx, q.ID, "")
			return h.edit(ctx, chatID, msgID, h.renderHosts(ctx, q.From.ID), hostsKeyboard(h.targets.All(), h.targetFor(q.From.ID).ID()))
		}
		h.answer(ctx, q.ID, "")
		text, kb := h.renderSection(ctx, q.From.ID, section)
		return h.edit(ctx, chatID, msgID, text, kb)

	case strings.HasPrefix(data, cbRefresh):
		section := strings.TrimPrefix(data, cbRefresh)
		h.answer(ctx, q.ID, "🔄")
		text, kb := h.renderSection(ctx, q.From.ID, section)
		return h.edit(ctx, chatID, msgID, text, kb)

	case strings.HasPrefix(data, cbTop):
		by := system.SortByCPU
		if strings.TrimPrefix(data, cbTop) == "mem" {
			by = system.SortByMem
		}
		h.answer(ctx, q.ID, "")
		client := h.targetFor(q.From.ID)
		procs, err := client.TopProcesses(ctx, 10, by)
		if err != nil {
			return h.edit(ctx, chatID, msgID, hostHeader(client)+"⚠️ "+esc(err.Error()), topKeyboard())
		}
		return h.edit(ctx, chatID, msgID, hostHeader(client)+RenderTop(procs, by), topKeyboard())

	case strings.HasPrefix(data, cbHost):
		id := strings.TrimPrefix(data, cbHost)
		client, ok := h.selectTarget(q.From.ID, id)
		if !ok {
			h.answer(ctx, q.ID, "Unknown host")
			return nil
		}
		h.answer(ctx, q.ID, "Selected "+client.Name())
		text, kb := h.renderSection(ctx, q.From.ID, "status")
		return h.edit(ctx, chatID, msgID, text, kb)

	case strings.HasPrefix(data, cbDockerList):
		raw := strings.TrimPrefix(data, cbDockerList)
		hostID, rawPage, ok := strings.Cut(raw, ":")
		if !ok {
			h.answer(ctx, q.ID, "Invalid page")
			return nil
		}
		page := 0
		fmt.Sscanf(rawPage, "%d", &page)
		return h.dockerCallbackList(ctx, q, chatID, msgID, hostID, page)

	case strings.HasPrefix(data, cbDockerAct):
		return h.dockerCallbackAction(ctx, q, chatID, msgID, strings.TrimPrefix(data, cbDockerAct))

	case strings.HasPrefix(data, cbExec):
		return h.execCallback(ctx, q, chatID, msgID, strings.TrimPrefix(data, cbExec))

	case strings.HasPrefix(data, cbLogs):
		return h.logsCallback(ctx, q, chatID, msgID, strings.TrimPrefix(data, cbLogs))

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
