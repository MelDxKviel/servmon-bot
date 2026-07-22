package bot

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"servmon-bot/internal/chart"
	"servmon-bot/internal/checks"
	"servmon-bot/internal/service"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
	tu "github.com/mymmrac/telego/telegoutil"
)

// Hosts lists every configured local/remote target and its reachability.
func (h *Handlers) Hosts(ctx *th.Context, msg telego.Message) error {
	return h.send(ctx, msg.Chat.ID, h.renderHosts(ctx, msg.From.ID), hostsKeyboard(h.targets.All(), h.targetFor(msg.From.ID).ID()))
}

// Host selects the target used by subsequent commands for this Telegram user.
func (h *Handlers) Host(ctx *th.Context, msg telego.Message) error {
	args := commandArgs(msg.Text)
	if len(args) == 0 {
		return h.Hosts(ctx, msg)
	}
	client, ok := h.selectTarget(msg.From.ID, args[0])
	if !ok {
		return h.send(ctx, msg.Chat.ID, "Unknown host <code>"+esc(args[0])+"</code>. Use /hosts.", nil)
	}
	text, kb := h.renderSection(ctx, msg.From.ID, "status")
	return h.send(ctx, msg.Chat.ID, "✅ Selected "+esc(client.Name())+"\n\n"+text, kb)
}

func (h *Handlers) renderHosts(ctx context.Context, userID int64) string {
	selected := h.targetFor(userID).ID()
	var b strings.Builder
	b.WriteString("<b>🖥 Monitored hosts</b>\n\n")
	for _, client := range h.targets.All() {
		icon := "🟢"
		if err := client.Ping(ctx); err != nil {
			icon = "🔴"
		}
		marker := ""
		if client.ID() == selected {
			marker = " · selected"
		}
		fmt.Fprintf(&b, "%s <b>%s</b> <code>%s</code>%s\n", icon, esc(client.Name()), esc(client.ID()), marker)
	}
	return strings.TrimRight(b.String(), "\n")
}

// Chart renders a PNG from persistent history.
func (h *Handlers) Chart(ctx *th.Context, msg telego.Message) error {
	if h.history == nil {
		return h.send(ctx, msg.Chat.ID, "History is disabled", nil)
	}
	metric, window := "cpu", 24*time.Hour
	args := commandArgs(msg.Text)
	if len(args) > 0 {
		metric = strings.ToLower(args[0])
	}
	if metric != "cpu" && metric != "mem" && metric != "disk" && metric != "load" {
		return h.send(ctx, msg.Chat.ID, "Usage: <code>/chart [cpu|mem|disk|load] [24h]</code>", nil)
	}
	if len(args) > 1 {
		parsed, err := time.ParseDuration(args[1])
		if err != nil || parsed <= 0 {
			return h.send(ctx, msg.Chat.ID, "Invalid duration", nil)
		}
		window = parsed
	}
	client := h.targetFor(msg.From.ID)
	points, err := h.history.Query(ctx, client.ID(), metric, time.Now().Add(-window))
	if err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ "+esc(err.Error()), nil)
	}
	if len(points) < 2 {
		return h.send(ctx, msg.Chat.ID, hostHeader(client)+"Not enough history yet (need at least two samples).", nil)
	}
	pngData, err := chart.Render(points, metric != "load")
	if err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ "+esc(err.Error()), nil)
	}
	minV, maxV := points[0].Value, points[0].Value
	for _, p := range points[1:] {
		minV = math.Min(minV, p.Value)
		maxV = math.Max(maxV, p.Value)
	}
	caption := fmt.Sprintf("📈 <b>%s · %s</b>\n%s · %d samples · min %.1f · max %.1f · last %.1f",
		esc(client.Name()), strings.ToUpper(metric), window, len(points), minV, maxV, points[len(points)-1].Value)
	photo := tu.Photo(tu.ID(msg.Chat.ID), tu.File(tu.NameReader(bytes.NewReader(pngData), metric+".png"))).WithCaption(caption).WithParseMode(telego.ModeHTML)
	_, err = ctx.Bot().SendPhoto(ctx, photo)
	return err
}

// Threshold changes a persisted threshold for the selected host.
func (h *Handlers) Threshold(ctx *th.Context, msg telego.Message) error {
	args := commandArgs(msg.Text)
	if len(args) != 2 {
		return h.send(ctx, msg.Chat.ID, "Usage: <code>/threshold &lt;cpu|mem|disk|load&gt; &lt;value&gt;</code>", nil)
	}
	value, err := strconv.ParseFloat(args[1], 64)
	if err != nil {
		return h.send(ctx, msg.Chat.ID, "Invalid threshold value", nil)
	}
	client := h.targetFor(msg.From.ID)
	if err := h.settings.Set(client.ID(), strings.ToLower(args[0]), value); err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ "+esc(err.Error()), nil)
	}
	h.log.Info("threshold changed", "user_id", msg.From.ID, "host", client.ID(), "metric", args[0], "value", value)
	return h.send(ctx, msg.Chat.ID, "✅ Saved\n\n"+h.renderAlerts(msg.From.ID), refreshKeyboard("alerts"))
}

// Services lists systemd units exposed by the selected target.
func (h *Handlers) Services(ctx *th.Context, msg telego.Message) error {
	client := h.targetFor(msg.From.ID)
	if !client.Capabilities().Services {
		return h.send(ctx, msg.Chat.ID, hostHeader(client)+"systemd monitoring is disabled or unavailable", nil)
	}
	units, err := client.Services(ctx)
	if err != nil {
		return h.send(ctx, msg.Chat.ID, hostHeader(client)+"⚠️ "+esc(err.Error()), nil)
	}
	return h.send(ctx, msg.Chat.ID, hostHeader(client)+renderServices(units), refreshKeyboard("services"))
}

func renderServices(units []service.Unit) string {
	if len(units) == 0 {
		return "<i>No matching systemd services.</i>"
	}
	var b strings.Builder
	b.WriteString("<b>⚙️ systemd services</b>\n\n")
	for i, unit := range units {
		if i >= 30 {
			fmt.Fprintf(&b, "\n<i>…and %d more</i>", len(units)-i)
			break
		}
		icon := "🟢"
		if unit.Active != "active" {
			icon = "🔴"
		}
		fmt.Fprintf(&b, "%s <code>%s</code> · %s/%s\n", icon, esc(unit.Name), esc(unit.Active), esc(unit.Sub))
	}
	return strings.TrimRight(b.String(), "\n")
}

// Checks runs the scheduled maintenance checks immediately.
func (h *Handlers) Checks(ctx *th.Context, msg telego.Message) error {
	client := h.targetFor(msg.From.ID)
	if !client.Capabilities().Checks {
		return h.send(ctx, msg.Chat.ID, hostHeader(client)+"Scheduled checks are disabled", nil)
	}
	result, err := client.RunChecks(ctx)
	if err != nil {
		return h.send(ctx, msg.Chat.ID, hostHeader(client)+"⚠️ "+esc(err.Error()), nil)
	}
	return h.send(ctx, msg.Chat.ID, hostHeader(client)+renderChecks(result), nil)
}

func renderChecks(result checks.Result) string {
	var b strings.Builder
	b.WriteString("<b>🧰 Maintenance checks</b>\n")
	if result.PackageCheckEnabled {
		fmt.Fprintf(&b, "Package updates: <b>%d</b>\n", result.PackageUpdates)
		if result.PackageError != "" {
			fmt.Fprintf(&b, "⚠️ %s\n", esc(result.PackageError))
		}
	} else {
		b.WriteString("Package check: disabled (set PACKAGE_CHECK_COMMAND)\n")
	}
	if len(result.LowDisks) == 0 {
		b.WriteString("Free space: ✅\n")
	} else {
		for _, d := range result.LowDisks {
			fmt.Fprintf(&b, "🔴 <code>%s</code>: %s free\n", esc(d.Mountpoint), bytesHuman(d.FreeBytes))
		}
	}
	fmt.Fprintf(&b, "<i>checked %s</i>", result.At.Format("2006-01-02 15:04:05"))
	return b.String()
}
