package bot

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"servmon-bot/internal/executor"
	"servmon-bot/internal/target"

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

	client := h.targetFor(msg.From.ID)
	if !client.Capabilities().Exec {
		return h.send(ctx, msg.Chat.ID, hostHeader(client)+"⛔ Command execution is disabled", nil)
	}
	tokenBytes := make([]byte, 8)
	if _, err := rand.Read(tokenBytes); err != nil {
		return h.send(ctx, msg.Chat.ID, "⚠️ Could not create confirmation", nil)
	}
	token := hex.EncodeToString(tokenBytes)
	h.mu.Lock()
	h.pendingExec[token] = pendingCommand{UserID: msg.From.ID, HostID: client.ID(), Command: cmd, Expires: time.Now().Add(2 * time.Minute)}
	h.mu.Unlock()
	text := hostHeader(client) + fmt.Sprintf("⚠️ Execute this command?\n<pre>%s</pre>\n<i>Confirmation expires in 2 minutes.</i>", esc(cmd))
	return h.send(ctx, msg.Chat.ID, text, execConfirmKeyboard(token))
}

func (h *Handlers) execCallback(ctx *th.Context, q telego.CallbackQuery, chatID int64, msgID int, payload string) error {
	action, token, ok := strings.Cut(payload, ":")
	if !ok {
		h.answer(ctx, q.ID, "Invalid confirmation")
		return nil
	}
	h.mu.Lock()
	pending, exists := h.pendingExec[token]
	if exists {
		delete(h.pendingExec, token)
	}
	h.mu.Unlock()
	if !exists || pending.UserID != q.From.ID || time.Now().After(pending.Expires) {
		h.answer(ctx, q.ID, "Confirmation expired")
		return nil
	}
	if action == "cancel" {
		h.answer(ctx, q.ID, "Cancelled")
		return h.edit(ctx, chatID, msgID, "❌ Command cancelled", nil)
	}
	if action != "run" {
		h.answer(ctx, q.ID, "Invalid action")
		return nil
	}
	client, ok := h.targets.Get(pending.HostID)
	if !ok {
		h.answer(ctx, q.ID, "Host unavailable")
		return nil
	}
	h.answer(ctx, q.ID, "Executing…")
	if err := h.edit(ctx, chatID, msgID, hostHeader(client)+"⏳ Executing…", nil); err != nil {
		h.log.Debug("edit exec progress", "err", err)
	}
	return h.runExec(ctx, q.From.ID, chatID, client, pending.Command)
}

func (h *Handlers) runExec(ctx *th.Context, userID, chatID int64, client target.Client, cmd string) error {
	res, err := client.Execute(ctx, cmd)
	if err != nil {
		switch {
		case errors.Is(err, executor.ErrDisabled):
			return h.send(ctx, chatID, "⛔ Command execution is disabled", nil)
		case errors.Is(err, executor.ErrNotAllowed):
			h.log.Warn("exec blocked", "user_id", userID, "host", client.ID(), "command", cmd)
			return h.send(ctx, chatID, "⛔ Command is not in the allowlist", nil)
		default:
			return h.send(ctx, chatID, "⚠️ "+esc(err.Error()), nil)
		}
	}

	// Audit log: who ran what, with which result.
	h.log.Info("exec",
		"user_id", userID,
		"host", client.ID(),
		"command", cmd,
		"exit_code", res.ExitCode,
		"duration", res.Duration.String(),
		"timed_out", res.TimedOut,
	)

	header := hostHeader(client) + h.execHeader(cmd, res)

	// If the output was truncated, attach the full output as a file.
	if res.Truncated {
		note := "output truncated — full output attached"
		if res.FullTruncated {
			note = "output truncated — attachment capped by EXEC_MAX_FILE_OUTPUT"
		}
		text := header + "<pre>" + esc(res.Output) + "</pre>\n<i>" + note + "</i>"
		if len([]rune(text)) > telegramMaxMessage {
			text = header + "<i>output is too long to preview — full output attached</i>"
		}
		if err := h.send(ctx, chatID, text, nil); err != nil {
			return err
		}
		return h.sendDocument(ctx, chatID, "output.txt", res.Full)
	}

	text := header + "<pre>" + esc(res.Output) + "</pre>"
	if len(text) > telegramMaxMessage {
		// Output fit the executor limit but the HTML wrapper pushed it over —
		// send as a file to be safe.
		if err := h.send(ctx, chatID, header+"<i>output attached</i>", nil); err != nil {
			return err
		}
		return h.sendDocument(ctx, chatID, "output.txt", res.Full)
	}
	return h.send(ctx, chatID, text, nil)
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
