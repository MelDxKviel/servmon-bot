package bot

import (
	"fmt"
	"servmon-bot/internal/docker"
	"servmon-bot/internal/target"
	"strconv"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// Callback data prefixes. Keep payloads under Telegram's 64-byte limit; for
// containers we always use the 12-char short ID.
const (
	cbRefresh    = "rf:"  // rf:<section>
	cbMenu       = "mn:"  // mn:<section>
	cbTop        = "top:" // top:cpu | top:mem
	cbDockerList = "dl:"  // dl:<host>:<page>
	cbDockerAct  = "dk:"  // dk:<host>:<action>:<shortid>
	cbHost       = "host:"
	cbExec       = "ex:"
	cbLogs       = "lg:" // lg:<host>:<shortid>:<tail>:<page>
)

// mainMenuKeyboard is shown by /start and /help.
func mainMenuKeyboard(caps target.Capabilities, multi, historyEnabled bool) *telego.InlineKeyboardMarkup {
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
	if caps.Docker {
		last = append(last, tu.InlineKeyboardButton("🐳 Docker").WithCallbackData(cbMenu+"docker"))
	}
	rows = append(rows, last)
	var extra []telego.InlineKeyboardButton
	if historyEnabled {
		extra = append(extra, tu.InlineKeyboardButton("📈 Chart").WithCallbackData(cbMenu+"charthelp"))
	}
	if caps.Services {
		extra = append(extra, tu.InlineKeyboardButton("⚙️ Services").WithCallbackData(cbMenu+"services"))
	}
	if multi {
		extra = append(extra, tu.InlineKeyboardButton("🖥 Hosts").WithCallbackData(cbMenu+"hosts"))
	}
	if len(extra) > 0 {
		rows = append(rows, extra)
	}
	return tu.InlineKeyboard(rows...)
}

func hostsKeyboard(targets []target.Client, selected string) *telego.InlineKeyboardMarkup {
	var rows [][]telego.InlineKeyboardButton
	for _, client := range targets {
		label := client.Name()
		if client.ID() == selected {
			label = "✅ " + label
		}
		rows = append(rows, tu.InlineKeyboardRow(tu.InlineKeyboardButton(label).WithCallbackData(cbHost+client.ID())))
	}
	rows = append(rows, tu.InlineKeyboardRow(tu.InlineKeyboardButton("🏠 Menu").WithCallbackData(cbMenu+"home")))
	return tu.InlineKeyboard(rows...)
}

func execConfirmKeyboard(token string) *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("✅ Execute").WithCallbackData(cbExec+"run:"+token),
		tu.InlineKeyboardButton("❌ Cancel").WithCallbackData(cbExec+"cancel:"+token),
	))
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
func containerKeyboard(containers []docker.Container, page, pageSize int, hostID string) *telego.InlineKeyboardMarkup {
	var rows [][]telego.InlineKeyboardButton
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
	for _, c := range containers[start:end] {
		id := c.ShortID()
		name := c.Name()
		if len(name) > 16 {
			name = name[:16]
		}
		prefix := cbDockerAct + hostID + ":"
		label := tu.InlineKeyboardButton("• " + name).WithCallbackData(prefix + "noop:" + id)
		var actions []telego.InlineKeyboardButton
		if c.State == "running" {
			actions = []telego.InlineKeyboardButton{
				tu.InlineKeyboardButton("📊").WithCallbackData(prefix + "stats:" + id),
				tu.InlineKeyboardButton("📜").WithCallbackData(prefix + "logs:" + id),
				tu.InlineKeyboardButton("⏹").WithCallbackData(prefix + "askstop:" + id),
				tu.InlineKeyboardButton("🔄").WithCallbackData(prefix + "askrestart:" + id),
			}
		} else {
			actions = []telego.InlineKeyboardButton{
				tu.InlineKeyboardButton("📜").WithCallbackData(prefix + "logs:" + id),
				tu.InlineKeyboardButton("▶️").WithCallbackData(prefix + "start:" + id),
			}
		}
		rows = append(rows, []telego.InlineKeyboardButton{label})
		rows = append(rows, actions)
	}
	if pages > 1 {
		var nav []telego.InlineKeyboardButton
		if page > 0 {
			nav = append(nav, tu.InlineKeyboardButton("⬅️").WithCallbackData(cbDockerList+hostID+":"+strconv.Itoa(page-1)))
		}
		nav = append(nav, tu.InlineKeyboardButton(fmt.Sprintf("%d/%d", page+1, pages)).WithCallbackData(cbDockerList+hostID+":"+strconv.Itoa(page)))
		if page+1 < pages {
			nav = append(nav, tu.InlineKeyboardButton("➡️").WithCallbackData(cbDockerList+hostID+":"+strconv.Itoa(page+1)))
		}
		rows = append(rows, nav)
	}
	rows = append(rows, tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("🔄 Refresh").WithCallbackData(cbDockerList+hostID+":"+strconv.Itoa(page)),
		tu.InlineKeyboardButton("🏠 Menu").WithCallbackData(cbMenu+"home"),
	))
	return tu.InlineKeyboard(rows...)
}

// confirmKeyboard asks the user to confirm a destructive container action.
func confirmKeyboard(hostID, action, id string) *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("✅ Confirm").WithCallbackData(cbDockerAct+hostID+":"+action+":"+id),
		tu.InlineKeyboardButton("❌ Cancel").WithCallbackData(cbDockerList+hostID+":0"),
	))
}

// backToContainersKeyboard returns to the container list.
func backToContainersKeyboard(hostID string) *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("⬅️ Containers").WithCallbackData(cbDockerList+hostID+":0"),
		tu.InlineKeyboardButton("🏠 Menu").WithCallbackData(cbMenu+"home"),
	))
}

func logsKeyboard(hostID, id string, tail, page, pages int) *telego.InlineKeyboardMarkup {
	var nav []telego.InlineKeyboardButton
	if page > 0 {
		nav = append(nav, tu.InlineKeyboardButton("⬅️").WithCallbackData(fmt.Sprintf("%s%s:%s:%d:%d", cbLogs, hostID, id, tail, page-1)))
	}
	nav = append(nav, tu.InlineKeyboardButton(fmt.Sprintf("%d/%d", page+1, pages)).WithCallbackData(fmt.Sprintf("%s%s:%s:%d:%d", cbLogs, hostID, id, tail, page)))
	if page+1 < pages {
		nav = append(nav, tu.InlineKeyboardButton("➡️").WithCallbackData(fmt.Sprintf("%s%s:%s:%d:%d", cbLogs, hostID, id, tail, page+1)))
	}
	rows := [][]telego.InlineKeyboardButton{nav, {
		tu.InlineKeyboardButton("⬅️ Containers").WithCallbackData(cbDockerList + hostID + ":0"),
		tu.InlineKeyboardButton("🏠 Menu").WithCallbackData(cbMenu + "home"),
	}}
	return tu.InlineKeyboard(rows...)
}
