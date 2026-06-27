package bot

import (
	"fmt"
	"strings"

	"servmon-bot/internal/alerts"
	"servmon-bot/internal/config"
)

// RenderAlerts builds the /alerts view: configured thresholds and live state.
func RenderAlerts(cfg *config.Config, states []alerts.RuleState) string {
	var b strings.Builder
	b.WriteString("<b>🔔 Alert configuration</b>\n")
	fmt.Fprintf(&b, "Poll interval: %s · cooldown: %s\n", cfg.PollInterval, cfg.AlertCooldown)
	fmt.Fprintf(&b, "CPU &gt; %.0f%% · RAM &gt; %.0f%% · Disk &gt; %.0f%%\n",
		cfg.CPUThreshold, cfg.MemThreshold, cfg.DiskThreshold)
	if cfg.LoadThreshold > 0 {
		fmt.Fprintf(&b, "Load(1m) &gt; %.2f\n", cfg.LoadThreshold)
	} else {
		b.WriteString("Load: disabled\n")
	}
	if cfg.DockerEnabled {
		if len(cfg.WatchContainers) > 0 {
			fmt.Fprintf(&b, "Watching containers: %s\n", esc(strings.Join(cfg.WatchContainers, ", ")))
		} else {
			b.WriteString("Watching containers: all\n")
		}
	}

	b.WriteString("\n<b>State</b>\n")
	if len(states) == 0 {
		b.WriteString("<i>All clear — no rules evaluated yet.</i>")
		return b.String()
	}

	active := 0
	for _, s := range states {
		icon := "🟢"
		suffix := "ok"
		if s.Active {
			icon = "🔴"
			suffix = "firing since " + s.Since.Format("15:04:05")
			active++
		}
		fmt.Fprintf(&b, "%s <b>%s</b> %s — %s\n", icon, esc(s.Title), esc(s.Detail), suffix)
	}
	if active == 0 {
		b.WriteString("\n<i>All rules nominal ✅</i>")
	}
	return b.String()
}
