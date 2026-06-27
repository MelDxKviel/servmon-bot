package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
)

// Docker handles /docker.
func (h *Handlers) Docker(ctx *th.Context, msg telego.Message) error {
	containers, err := h.docker.List(ctx, true)
	if err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ Docker error: "+esc(err.Error()), nil)
	}
	return h.send(ctx, msg.Chat.ID, RenderContainerList(containers), containerKeyboard(containers))
}

// Logs handles /logs <name> [lines].
func (h *Handlers) Logs(ctx *th.Context, msg telego.Message) error {
	args := commandArgs(msg.Text)
	if len(args) == 0 {
		return h.send(ctx, msg.Chat.ID, "Usage: <code>/logs &lt;name&gt; [lines]</code>", nil)
	}
	name := args[0]
	tail := 50
	if len(args) > 1 {
		if n, err := strconv.Atoi(args[1]); err == nil && n > 0 && n <= 1000 {
			tail = n
		}
	}
	logs, err := h.docker.Logs(ctx, name, tail)
	if err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ "+esc(err.Error()), nil)
	}
	return h.send(ctx, msg.Chat.ID, RenderLogs(name, logs, telegramMaxMessage), backToContainersKeyboard())
}

// dockerCallbackList renders the container list into an existing message.
func (h *Handlers) dockerCallbackList(ctx *th.Context, q telego.CallbackQuery, chatID int64, msgID int) error {
	h.answer(ctx, q.ID, "🔄")
	containers, err := h.docker.List(ctx, true)
	if err != nil {
		return h.edit(ctx, chatID, msgID, "⚠️ Docker error: "+esc(err.Error()), backToContainersKeyboard())
	}
	return h.edit(ctx, chatID, msgID, RenderContainerList(containers), containerKeyboard(containers))
}

// dockerCallbackAction handles per-container button presses.
func (h *Handlers) dockerCallbackAction(ctx *th.Context, q telego.CallbackQuery, chatID int64, msgID int, payload string) error {
	action, id, ok := strings.Cut(payload, ":")
	if !ok {
		h.answer(ctx, q.ID, "")
		return nil
	}

	switch action {
	case "noop":
		h.answer(ctx, q.ID, h.containerName(ctx, id))
		return nil

	case "stats":
		h.answer(ctx, q.ID, "")
		s, err := h.docker.Stats(ctx, id)
		if err != nil {
			return h.edit(ctx, chatID, msgID, "⚠️ "+esc(err.Error()), backToContainersKeyboard())
		}
		return h.edit(ctx, chatID, msgID, RenderStats(h.containerName(ctx, id), s), backToContainersKeyboard())

	case "logs":
		h.answer(ctx, q.ID, "")
		logs, err := h.docker.Logs(ctx, id, 50)
		if err != nil {
			return h.edit(ctx, chatID, msgID, "⚠️ "+esc(err.Error()), backToContainersKeyboard())
		}
		return h.edit(ctx, chatID, msgID, RenderLogs(h.containerName(ctx, id), logs, telegramMaxMessage), backToContainersKeyboard())

	case "start":
		if err := h.docker.Start(ctx, id); err != nil {
			h.answer(ctx, q.ID, "⚠️ "+err.Error())
			return nil
		}
		h.log.Info("docker action", "user_id", q.From.ID, "action", "start", "container", id)
		h.answer(ctx, q.ID, "▶️ Started")
		return h.dockerCallbackList(ctx, q, chatID, msgID)

	case "askstop":
		h.answer(ctx, q.ID, "")
		return h.edit(ctx, chatID, msgID,
			fmt.Sprintf("⏹ Stop <b>%s</b>?", esc(h.containerName(ctx, id))),
			confirmKeyboard("stop", id))

	case "askrestart":
		h.answer(ctx, q.ID, "")
		return h.edit(ctx, chatID, msgID,
			fmt.Sprintf("🔄 Restart <b>%s</b>?", esc(h.containerName(ctx, id))),
			confirmKeyboard("restart", id))

	case "stop":
		if err := h.docker.Stop(ctx, id); err != nil {
			h.answer(ctx, q.ID, "⚠️ "+err.Error())
			return nil
		}
		h.log.Info("docker action", "user_id", q.From.ID, "action", "stop", "container", id)
		h.answer(ctx, q.ID, "⏹ Stopped")
		return h.dockerCallbackList(ctx, q, chatID, msgID)

	case "restart":
		if err := h.docker.Restart(ctx, id); err != nil {
			h.answer(ctx, q.ID, "⚠️ "+err.Error())
			return nil
		}
		h.log.Info("docker action", "user_id", q.From.ID, "action", "restart", "container", id)
		h.answer(ctx, q.ID, "🔄 Restarted")
		return h.dockerCallbackList(ctx, q, chatID, msgID)

	default:
		h.answer(ctx, q.ID, "")
		return nil
	}
}

// containerName returns a friendly name for a container ID, falling back to the ID.
func (h *Handlers) containerName(ctx context.Context, id string) string {
	insp, err := h.docker.Inspect(ctx, id)
	if err != nil {
		return id
	}
	return strings.TrimPrefix(insp.Name, "/")
}

// commandArgs returns the whitespace-separated arguments after a /command.
func commandArgs(text string) []string {
	fields := strings.Fields(text)
	if len(fields) <= 1 {
		return nil
	}
	return fields[1:]
}
