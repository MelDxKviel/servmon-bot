package bot

import (
	th "github.com/mymmrac/telego/telegohandler"
)

func (a *App) registerRoutes() {
	h := a.h

	// Commands
	a.bh.HandleMessage(h.Start, th.CommandEqual("start"))
	a.bh.HandleMessage(h.Start, th.CommandEqual("help"))
	a.bh.HandleMessage(h.Status, th.CommandEqual("status"))
	a.bh.HandleMessage(h.CPU, th.CommandEqual("cpu"))
	a.bh.HandleMessage(h.Mem, th.CommandEqual("mem"))
	a.bh.HandleMessage(h.Disk, th.CommandEqual("disk"))
	a.bh.HandleMessage(h.Net, th.CommandEqual("net"))
	a.bh.HandleMessage(h.Top, th.CommandEqual("top"))
	a.bh.HandleMessage(h.Uptime, th.CommandEqual("uptime"))
	a.bh.HandleMessage(h.Alerts, th.CommandEqual("alerts"))
	a.bh.HandleMessage(h.Hosts, th.CommandEqual("hosts"))
	a.bh.HandleMessage(h.Host, th.CommandEqual("host"))
	a.bh.HandleMessage(h.Chart, th.CommandEqual("chart"))
	a.bh.HandleMessage(h.Threshold, th.CommandEqual("threshold"))
	a.bh.HandleMessage(h.Services, th.CommandEqual("services"))
	a.bh.HandleMessage(h.Checks, th.CommandEqual("checks"))
	a.bh.HandleMessage(h.Docker, th.CommandEqual("docker"))
	a.bh.HandleMessage(h.Logs, th.CommandEqual("logs"))
	a.bh.HandleMessage(h.Exec, th.CommandEqual("exec"))

	// Unknown commands
	a.bh.HandleMessage(h.Unknown, th.AnyCommand())

	// Callback queries (single dispatcher)
	a.bh.HandleCallbackQuery(h.OnCallback, th.AnyCallbackQueryWithMessage())
}
