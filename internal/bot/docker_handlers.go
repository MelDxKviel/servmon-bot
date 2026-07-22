package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"servmon-bot/internal/docker"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
)

// Docker handles /docker.
func (h *Handlers) Docker(ctx *th.Context, msg telego.Message) error {
	client := h.targetFor(msg.From.ID)
	if !client.Capabilities().Docker {
		return h.send(ctx, msg.Chat.ID, hostHeader(client)+"⛔ Docker is disabled on this host", nil)
	}
	containers, err := client.Containers(ctx, true)
	if err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ Docker error: "+esc(err.Error()), nil)
	}
	return h.send(ctx, msg.Chat.ID, h.renderContainers(client, containers, 0), containerKeyboard(containers, 0, h.cfg.DockerPageSize, client.ID()))
}

// Logs handles /logs <name> [lines].
func (h *Handlers) Logs(ctx *th.Context, msg telego.Message) error {
	args := commandArgs(msg.Text)
	if len(args) == 0 {
		return h.send(ctx, msg.Chat.ID, "Usage: <code>/logs &lt;name&gt; [lines]</code>", nil)
	}
	name := args[0]
	client := h.targetFor(msg.From.ID)
	if !client.Capabilities().Docker {
		return h.send(ctx, msg.Chat.ID, hostHeader(client)+"⛔ Docker is disabled on this host", nil)
	}
	tail := 50
	if len(args) > 1 {
		if n, err := strconv.Atoi(args[1]); err == nil && n > 0 && n <= 1000 {
			tail = n
		}
	}
	insp, err := client.InspectContainer(ctx, name)
	if err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ "+esc(err.Error()), nil)
	}
	id, displayName := insp.ID, strings.TrimPrefix(insp.Name, "/")
	if len(id) > 12 {
		id = id[:12]
	}
	logs, err := client.ContainerLogs(ctx, id, tail)
	if err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ "+esc(err.Error()), nil)
	}
	text, kb := h.renderLogPage(client, displayName, id, logs, tail, 0)
	return h.send(ctx, msg.Chat.ID, text, kb)
}

// dockerCallbackList renders the container list into an existing message.
func (h *Handlers) dockerCallbackList(ctx *th.Context, q telego.CallbackQuery, chatID int64, msgID int, hostID string, page int) error {
	h.answer(ctx, q.ID, "🔄")
	client, ok := h.targets.Get(hostID)
	if !ok {
		h.answer(ctx, q.ID, "Unknown host")
		return nil
	}
	containers, err := client.Containers(ctx, true)
	if err != nil {
		return h.edit(ctx, chatID, msgID, "⚠️ Docker error: "+esc(err.Error()), backToContainersKeyboard(hostID))
	}
	return h.edit(ctx, chatID, msgID, h.renderContainers(client, containers, page), containerKeyboard(containers, page, h.cfg.DockerPageSize, hostID))
}

// dockerCallbackAction handles per-container button presses.
func (h *Handlers) dockerCallbackAction(ctx *th.Context, q telego.CallbackQuery, chatID int64, msgID int, payload string) error {
	parts := strings.Split(payload, ":")
	if len(parts) != 3 {
		h.answer(ctx, q.ID, "")
		return nil
	}
	hostID, action, id := parts[0], parts[1], parts[2]
	client, ok := h.targets.Get(hostID)
	if !ok {
		h.answer(ctx, q.ID, "Unknown host")
		return nil
	}

	switch action {
	case "noop":
		h.answer(ctx, q.ID, h.containerName(ctx, client, id))
		return nil

	case "stats":
		h.answer(ctx, q.ID, "")
		s, err := client.ContainerStats(ctx, id)
		if err != nil {
			return h.edit(ctx, chatID, msgID, "⚠️ "+esc(err.Error()), backToContainersKeyboard(hostID))
		}
		return h.edit(ctx, chatID, msgID, hostHeader(client)+RenderStats(h.containerName(ctx, client, id), s), backToContainersKeyboard(hostID))

	case "logs":
		h.answer(ctx, q.ID, "")
		logs, err := client.ContainerLogs(ctx, id, 50)
		if err != nil {
			return h.edit(ctx, chatID, msgID, "⚠️ "+esc(err.Error()), backToContainersKeyboard(hostID))
		}
		text, kb := h.renderLogPage(client, h.containerName(ctx, client, id), id, logs, 50, 0)
		return h.edit(ctx, chatID, msgID, text, kb)

	case "start":
		if err := client.ContainerAction(ctx, id, "start"); err != nil {
			h.answer(ctx, q.ID, "⚠️ "+err.Error())
			return nil
		}
		h.log.Info("docker action", "user_id", q.From.ID, "host", client.ID(), "action", "start", "container", id)
		h.answer(ctx, q.ID, "▶️ Started")
		return h.dockerCallbackList(ctx, q, chatID, msgID, hostID, 0)

	case "askstop":
		h.answer(ctx, q.ID, "")
		return h.edit(ctx, chatID, msgID,
			fmt.Sprintf("⏹ Stop <b>%s</b> on %s?", esc(h.containerName(ctx, client, id)), esc(client.Name())),
			confirmKeyboard(hostID, "stop", id))

	case "askrestart":
		h.answer(ctx, q.ID, "")
		return h.edit(ctx, chatID, msgID,
			fmt.Sprintf("🔄 Restart <b>%s</b> on %s?", esc(h.containerName(ctx, client, id)), esc(client.Name())),
			confirmKeyboard(hostID, "restart", id))

	case "stop":
		if err := client.ContainerAction(ctx, id, "stop"); err != nil {
			h.answer(ctx, q.ID, "⚠️ "+err.Error())
			return nil
		}
		h.log.Info("docker action", "user_id", q.From.ID, "host", client.ID(), "action", "stop", "container", id)
		h.answer(ctx, q.ID, "⏹ Stopped")
		return h.dockerCallbackList(ctx, q, chatID, msgID, hostID, 0)

	case "restart":
		if err := client.ContainerAction(ctx, id, "restart"); err != nil {
			h.answer(ctx, q.ID, "⚠️ "+err.Error())
			return nil
		}
		h.log.Info("docker action", "user_id", q.From.ID, "host", client.ID(), "action", "restart", "container", id)
		h.answer(ctx, q.ID, "🔄 Restarted")
		return h.dockerCallbackList(ctx, q, chatID, msgID, hostID, 0)

	default:
		h.answer(ctx, q.ID, "")
		return nil
	}
}

func (h *Handlers) logsCallback(ctx *th.Context, q telego.CallbackQuery, chatID int64, msgID int, payload string) error {
	parts := strings.Split(payload, ":")
	if len(parts) != 4 {
		h.answer(ctx, q.ID, "Invalid log page")
		return nil
	}
	hostID, id := parts[0], parts[1]
	tail, err1 := strconv.Atoi(parts[2])
	page, err2 := strconv.Atoi(parts[3])
	client, ok := h.targets.Get(hostID)
	if !ok || err1 != nil || err2 != nil || tail < 1 || tail > 1000 {
		h.answer(ctx, q.ID, "Invalid log page")
		return nil
	}
	logs, err := client.ContainerLogs(ctx, id, tail)
	if err != nil {
		h.answer(ctx, q.ID, "⚠️ "+err.Error())
		return nil
	}
	text, kb := h.renderLogPage(client, h.containerName(ctx, client, id), id, logs, tail, page)
	h.answer(ctx, q.ID, "")
	return h.edit(ctx, chatID, msgID, text, kb)
}

func (h *Handlers) renderLogPage(client interface {
	ID() string
	Name() string
}, name, id, logs string, tail, page int) (string, *telego.InlineKeyboardMarkup) {
	const pageSize = 40
	lines := strings.Split(strings.TrimRight(logs, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines[0] = "(no output)"
	}
	pages := (len(lines) + pageSize - 1) / pageSize
	if pages < 1 {
		pages = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}
	start := page * pageSize
	end := start + pageSize
	if end > len(lines) {
		end = len(lines)
	}
	text := hostHeader(client) + RenderLogs(name, strings.Join(lines[start:end], "\n"), telegramMaxMessage-80)
	if pages > 1 {
		text += fmt.Sprintf("\n<i>lines page %d/%d</i>", page+1, pages)
	}
	return text, logsKeyboard(client.ID(), id, tail, page, pages)
}

// containerName returns a friendly name for a container ID, falling back to the ID.
func (h *Handlers) containerName(ctx context.Context, client interface {
	InspectContainer(context.Context, string) (*docker.InspectResult, error)
}, id string) string {
	insp, err := client.InspectContainer(ctx, id)
	if err != nil {
		return id
	}
	return strings.TrimPrefix(insp.Name, "/")
}

func (h *Handlers) renderContainers(client interface {
	ID() string
	Name() string
}, containers []docker.Container, page int) string {
	pageSize := h.cfg.DockerPageSize
	pages := (len(containers) + pageSize - 1) / pageSize
	if pages < 1 {
		pages = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}
	start := page * pageSize
	end := start + pageSize
	if end > len(containers) {
		end = len(containers)
	}
	text := hostHeader(client) + RenderContainerList(containers[start:end])
	if pages > 1 {
		text += fmt.Sprintf("\n\n<i>page %d/%d · %d containers</i>", page+1, pages, len(containers))
	}
	return text
}

// commandArgs returns the whitespace-separated arguments after a /command.
func commandArgs(text string) []string {
	fields := strings.Fields(text)
	if len(fields) <= 1 {
		return nil
	}
	return fields[1:]
}
