package bot

import (
	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
	tu "github.com/mymmrac/telego/telegoutil"
)

// senderID extracts the user ID from the most common update types.
func senderID(u telego.Update) int64 {
	switch {
	case u.Message != nil && u.Message.From != nil:
		return u.Message.From.ID
	case u.CallbackQuery != nil:
		return u.CallbackQuery.From.ID
	case u.EditedMessage != nil && u.EditedMessage.From != nil:
		return u.EditedMessage.From.ID
	case u.ChannelPost != nil && u.ChannelPost.From != nil:
		return u.ChannelPost.From.ID
	}
	return 0
}

// updateSummary returns a short description for audit logging.
func updateSummary(u telego.Update) string {
	switch {
	case u.Message != nil:
		return "message: " + u.Message.Text
	case u.CallbackQuery != nil:
		return "callback: " + u.CallbackQuery.Data
	default:
		return "update"
	}
}

func (a *App) registerMiddleware() {
	a.bh.Use(a.recoverMiddleware)
	a.bh.Use(a.authMiddleware)
	a.bh.Use(a.auditMiddleware)
}

// recoverMiddleware traps panics in handlers so one bad update can't crash the bot.
func (a *App) recoverMiddleware(ctx *th.Context, update telego.Update) (err error) {
	defer func() {
		if r := recover(); r != nil {
			a.log.Error("handler panic", "panic", r, "update_id", update.UpdateID)
			err = nil
		}
	}()
	return ctx.Next(update)
}

// authMiddleware drops updates from non-allowlisted users.
func (a *App) authMiddleware(ctx *th.Context, update telego.Update) error {
	id := senderID(update)
	if !a.cfg.IsAdmin(id) {
		a.log.Warn("access denied", "user_id", id, "summary", updateSummary(update))
		// Answer callback queries so the client's spinner stops; ignore messages.
		if update.CallbackQuery != nil {
			_ = ctx.Bot().AnswerCallbackQuery(ctx, tu.CallbackQuery(update.CallbackQuery.ID).
				WithText("⛔ Access denied"))
		}
		return nil // stop the chain
	}
	return ctx.Next(update)
}

// auditMiddleware logs every admin action.
func (a *App) auditMiddleware(ctx *th.Context, update telego.Update) error {
	a.log.Info("admin action", "user_id", senderID(update), "summary", updateSummary(update))
	return ctx.Next(update)
}
