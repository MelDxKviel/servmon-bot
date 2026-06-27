package bot

import (
	"servmon-bot/internal/docker"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// Callback data prefixes. Keep payloads under Telegram's 64-byte limit; for
// containers we always use the 12-char short ID.
const (
	cbRefresh    = "rf:"  // rf:<section>
	cbMenu       = "mn:"  // mn:<section>
	cbTop        = "top:" // top:cpu | top:mem
	cbDockerList = "dk:list"
	cbDockerAct  = "dk:" // dk:<action>:<shortid>
)

// mainMenuKeyboard is shown by /start and /help.
func mainMenuKeyboard(dockerEnabled bool) *telego.InlineKeyboardMarkup {
	rows := [][]telego.InlineKeyboardButton{
		{
			tu.InlineKeyboardButton("📊 Status").WithCallbackData(cbMenu + "status"),
			tu.InlineKeyboardButton("🧠 CPU").WithCallbackData(cbMenu + "cpu"),
			tu.InlineKeyboardButton("💾 RAM").WithCallbackData(cbMenu + "mem"),
		},
		{
			tu.InlineKeyboardButton("🗄 Disk").WithCallbackData(cbMenu + "disk"),
			tu.InlineKeyboardButton("🌐 Net").WithCallbackData(cbMenu + "net"),
			tu.InlineKeyboardButton("🔝 Top").WithCallbackData(cbMenu + "top"),
		},
	}
	last := []telego.InlineKeyboardButton{
		tu.InlineKeyboardButton("⏱ Uptime").WithCallbackData(cbMenu + "uptime"),
		tu.InlineKeyboardButton("🔔 Alerts").WithCallbackData(cbMenu + "alerts"),
	}
	if dockerEnabled {
		last = append(last, tu.InlineKeyboardButton("🐳 Docker").WithCallbackData(cbMenu+"docker"))
	}
	rows = append(rows, last)
	return tu.InlineKeyboard(rows...)
}

// refreshKeyboard returns a single "Refresh" button targeting a section.
func refreshKeyboard(section string) *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("🔄 Refresh").WithCallbackData(cbRefresh+section),
		tu.InlineKeyboardButton("🏠 Menu").WithCallbackData(cbMenu+"home"),
	))
}

// topKeyboard offers CPU/memory sorting plus refresh.
func topKeyboard() *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("By CPU").WithCallbackData(cbTop+"cpu"),
		tu.InlineKeyboardButton("By RAM").WithCallbackData(cbTop+"mem"),
		tu.InlineKeyboardButton("🏠 Menu").WithCallbackData(cbMenu+"home"),
	))
}

// containerKeyboard builds per-container action rows for the /docker list.
func containerKeyboard(containers []docker.Container) *telego.InlineKeyboardMarkup {
	var rows [][]telego.InlineKeyboardButton
	for _, c := range containers {
		id := c.ShortID()
		name := c.Name()
		if len(name) > 16 {
			name = name[:16]
		}
		label := tu.InlineKeyboardButton("• " + name).WithCallbackData(cbDockerAct + "noop:" + id)
		var actions []telego.InlineKeyboardButton
		if c.State == "running" {
			actions = []telego.InlineKeyboardButton{
				tu.InlineKeyboardButton("📊").WithCallbackData(cbDockerAct + "stats:" + id),
				tu.InlineKeyboardButton("📜").WithCallbackData(cbDockerAct + "logs:" + id),
				tu.InlineKeyboardButton("⏹").WithCallbackData(cbDockerAct + "askstop:" + id),
				tu.InlineKeyboardButton("🔄").WithCallbackData(cbDockerAct + "askrestart:" + id),
			}
		} else {
			actions = []telego.InlineKeyboardButton{
				tu.InlineKeyboardButton("📜").WithCallbackData(cbDockerAct + "logs:" + id),
				tu.InlineKeyboardButton("▶️").WithCallbackData(cbDockerAct + "start:" + id),
			}
		}
		rows = append(rows, []telego.InlineKeyboardButton{label})
		rows = append(rows, actions)
	}
	rows = append(rows, tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("🔄 Refresh").WithCallbackData(cbDockerList),
		tu.InlineKeyboardButton("🏠 Menu").WithCallbackData(cbMenu+"home"),
	))
	return tu.InlineKeyboard(rows...)
}

// confirmKeyboard asks the user to confirm a destructive container action.
func confirmKeyboard(action, id string) *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("✅ Confirm").WithCallbackData(cbDockerAct+action+":"+id),
		tu.InlineKeyboardButton("❌ Cancel").WithCallbackData(cbDockerList),
	))
}

// backToContainersKeyboard returns to the container list.
func backToContainersKeyboard() *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("⬅️ Containers").WithCallbackData(cbDockerList),
		tu.InlineKeyboardButton("🏠 Menu").WithCallbackData(cbMenu+"home"),
	))
}
