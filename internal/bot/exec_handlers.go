package bot

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"servmon-bot/internal/executor"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
	tu "github.com/mymmrac/telego/telegoutil"
)

// Exec handles /exec <command>.
func (h *Handlers) Exec(ctx *th.Context, msg telego.Message) error {
	cmd := commandRest(msg.Text)
	if cmd == "" {
		return h.send(ctx, msg.Chat.ID, "Usage: <code>/exec &lt;command&gt;</code>", nil)
	}

	res, err := h.exec.Run(ctx, cmd)
	if err != nil {
		switch {
		case errors.Is(err, executor.ErrDisabled):
			return h.send(ctx, msg.Chat.ID, "⛔ Command execution is disabled", nil)
		case errors.Is(err, executor.ErrNotAllowed):
			h.log.Warn("exec blocked", "user_id", msg.From.ID, "command", cmd)
			return h.send(ctx, msg.Chat.ID, "⛔ Command is not in the allowlist", nil)
		default:
			return h.send(ctx, msg.Chat.ID, "⚠️ "+esc(err.Error()), nil)
		}
	}

	// Audit log: who ran what, with which result.
	h.log.Info("exec",
		"user_id", msg.From.ID,
		"command", cmd,
		"exit_code", res.ExitCode,
		"duration", res.Duration.String(),
		"timed_out", res.TimedOut,
	)

	header := h.execHeader(cmd, res)

	// If the output was truncated, attach the full output as a file.
	if res.Truncated {
		text := header + "<pre>" + esc(res.Output) + "</pre>\n<i>output truncated — full output attached</i>"
		if err := h.send(ctx, msg.Chat.ID, clip(text, telegramMaxMessage), nil); err != nil {
			return err
		}
		return h.sendDocument(ctx, msg.Chat.ID, "output.txt", res.Full)
	}

	text := header + "<pre>" + esc(res.Output) + "</pre>"
	if len(text) > telegramMaxMessage {
		// Output fit the executor limit but the HTML wrapper pushed it over —
		// send as a file to be safe.
		if err := h.send(ctx, msg.Chat.ID, header+"<i>output attached</i>", nil); err != nil {
			return err
		}
		return h.sendDocument(ctx, msg.Chat.ID, "output.txt", res.Full)
	}
	return h.send(ctx, msg.Chat.ID, text, nil)
}

func (h *Handlers) execHeader(cmd string, res *executor.Result) string {
	status := "✅"
	if res.ExitCode != 0 {
		status = "❌"
	}
	extra := ""
	if res.TimedOut {
		extra = " <i>(timed out)</i>"
	}
	return fmt.Sprintf("%s <code>%s</code>\nexit %d · %s%s\n",
		status, esc(cmd), res.ExitCode, res.Duration.Round(time.Millisecond), extra)
}

func (h *Handlers) sendDocument(ctx *th.Context, chatID int64, name string, data []byte) error {
	doc := tu.Document(tu.ID(chatID), tu.File(tu.NameReader(bytes.NewReader(data), name)))
	_, err := ctx.Bot().SendDocument(ctx, doc)
	return err
}

// commandRest returns everything after the first token of a command message.
func commandRest(text string) string {
	text = strings.TrimSpace(text)
	idx := strings.IndexAny(text, " \t\n")
	if idx == -1 {
		return ""
	}
	return strings.TrimSpace(text[idx+1:])
}

// clip truncates s to at most max runes, appending an ellipsis if cut.
func clip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
