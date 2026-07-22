package bot

import (
	"fmt"
	"html"
	"strings"
	"time"

	"servmon-bot/internal/docker"
	"servmon-bot/internal/system"
)

// esc HTML-escapes text for Telegram's HTML parse mode.
func esc(s string) string { return html.EscapeString(s) }

// bytesHuman formats a byte count as a human readable string.
func bytesHuman(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// rate formats bytes-per-second.
func rate(bps float64) string {
	return bytesHuman(uint64(bps)) + "/s"
}

// indicator returns a traffic-light emoji based on percentage thresholds.
func indicator(pct float64) string {
	switch {
	case pct >= 90:
		return "🔴"
	case pct >= 75:
		return "🟡"
	default:
		return "🟢"
	}
}

// progressBar renders a textual bar like [████████░░] 80%.
func progressBar(pct float64) string {
	const width = 10
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int(pct/100*width + 0.5)
	if filled > width {
		filled = width
	}
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	return fmt.Sprintf("[%s] %.0f%%", bar, pct)
}

// humanDuration renders a duration compactly (e.g. "3d 4h 12m").
func humanDuration(d time.Duration) string {
	d = d.Round(time.Minute)
	days := d / (24 * time.Hour)
	d -= days * 24 * time.Hour
	h := d / time.Hour
	d -= h * time.Hour
	m := d / time.Minute
	var b strings.Builder
	if days > 0 {
		fmt.Fprintf(&b, "%dd ", days)
	}
	if h > 0 || days > 0 {
		fmt.Fprintf(&b, "%dh ", h)
	}
	fmt.Fprintf(&b, "%dm", m)
	return b.String()
}

// RenderDashboard builds the /status overview.
func RenderDashboard(s *system.Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<b>🖥 %s</b>\n", esc(s.Host.Hostname))
	fmt.Fprintf(&b, "<i>%s %s · %s</i>\n\n",
		esc(s.Host.Platform), esc(s.Host.PlatformVersion), esc(s.Host.KernelArch))

	fmt.Fprintf(&b, "%s <b>CPU</b> (%d cores)\n%s\n\n",
		indicator(s.CPUPercent), s.Cores, progressBar(s.CPUPercent))

	fmt.Fprintf(&b, "%s <b>RAM</b> %s / %s\n%s\n",
		indicator(s.Mem.Percent), bytesHuman(s.Mem.Used), bytesHuman(s.Mem.Total),
		progressBar(s.Mem.Percent))
	if s.Swap.Total > 0 {
		fmt.Fprintf(&b, "%s <b>Swap</b> %s / %s — %s\n",
			indicator(s.Swap.Percent), bytesHuman(s.Swap.Used), bytesHuman(s.Swap.Total),
			progressBar(s.Swap.Percent))
	}
	b.WriteString("\n")

	if len(s.Disks) > 0 {
		b.WriteString("<b>💾 Disks</b>\n")
		for i, d := range s.Disks {
			if i >= 12 {
				fmt.Fprintf(&b, "<i>…and %d more mounts</i>\n", len(s.Disks)-i)
				break
			}
			fmt.Fprintf(&b, "%s <code>%s</code> %s / %s\n%s\n",
				indicator(d.Percent), esc(d.Mountpoint),
				bytesHuman(d.Used), bytesHuman(d.Total), progressBar(d.Percent))
		}
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "<b>📈 Load</b> %.2f / %.2f / %.2f\n",
		s.Load.Load1, s.Load.Load5, s.Load.Load15)
	if len(s.Temperatures) > 0 {
		b.WriteString("<b>🌡 Temperature</b> ")
		for i, sensor := range s.Temperatures {
			if i >= 4 {
				break
			}
			if i > 0 {
				b.WriteString(" · ")
			}
			fmt.Fprintf(&b, "%s %.1f°C", esc(sensor.Key), sensor.Temp)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "<b>⏱ Uptime</b> %s\n", humanDuration(s.Host.Uptime))
	fmt.Fprintf(&b, "<i>updated %s</i>", s.TakenAt.Format("15:04:05"))
	return b.String()
}

// RenderCPU builds the /cpu view.
func RenderCPU(s *system.Snapshot, perCore []float64) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s <b>CPU</b> — %.1f%% (%d cores)\n%s\n",
		indicator(s.CPUPercent), s.CPUPercent, s.Cores, progressBar(s.CPUPercent))
	fmt.Fprintf(&b, "<b>Load</b> %.2f / %.2f / %.2f\n",
		s.Load.Load1, s.Load.Load5, s.Load.Load15)
	if len(perCore) > 0 {
		b.WriteString("\n<b>Per core</b>\n<pre>")
		for i, p := range perCore {
			if i >= 64 {
				fmt.Fprintf(&b, "…and %d more cores\n", len(perCore)-i)
				break
			}
			fmt.Fprintf(&b, "cpu%-2d %s\n", i, progressBar(p))
		}
		b.WriteString("</pre>")
	}
	return b.String()
}

// RenderMem builds the /mem view.
func RenderMem(s *system.Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s <b>RAM</b>\n", indicator(s.Mem.Percent))
	fmt.Fprintf(&b, "Used: %s\nFree: %s\nTotal: %s\n%s\n",
		bytesHuman(s.Mem.Used), bytesHuman(s.Mem.Available), bytesHuman(s.Mem.Total),
		progressBar(s.Mem.Percent))
	b.WriteString("\n")
	if s.Swap.Total > 0 {
		fmt.Fprintf(&b, "%s <b>Swap</b>\n", indicator(s.Swap.Percent))
		fmt.Fprintf(&b, "Used: %s\nTotal: %s\n%s",
			bytesHuman(s.Swap.Used), bytesHuman(s.Swap.Total), progressBar(s.Swap.Percent))
	} else {
		b.WriteString("<i>No swap configured</i>")
	}
	return b.String()
}

// RenderDisk builds the /disk view.
func RenderDisk(disks []system.DiskInfo) string {
	if len(disks) == 0 {
		return "<i>No mounted filesystems found</i>"
	}
	var b strings.Builder
	b.WriteString("<b>💾 Disks</b>\n\n")
	for i, d := range disks {
		if i >= 24 {
			fmt.Fprintf(&b, "<i>…and %d more mounts</i>\n", len(disks)-i)
			break
		}
		fmt.Fprintf(&b, "%s <code>%s</code> <i>(%s)</i>\n", indicator(d.Percent), esc(d.Mountpoint), esc(d.Fstype))
		fmt.Fprintf(&b, "%s\n%s used · %s free · %s total\n\n",
			progressBar(d.Percent), bytesHuman(d.Used), bytesHuman(d.Free), bytesHuman(d.Total))
	}
	return strings.TrimRight(b.String(), "\n")
}

// RenderNet builds the /net view.
func RenderNet(nics []system.NetInfo) string {
	if len(nics) == 0 {
		return "<i>No network interfaces found</i>"
	}
	var b strings.Builder
	b.WriteString("<b>🌐 Network</b>\n\n")
	shown := 0
	for _, n := range nics {
		if n.BytesRecv == 0 && n.BytesSent == 0 {
			continue
		}
		fmt.Fprintf(&b, "<b>%s</b>\n", esc(n.Name))
		fmt.Fprintf(&b, "↓ %s  ↑ %s\n", bytesHuman(n.BytesRecv), bytesHuman(n.BytesSent))
		if n.RecvPerSec > 0 || n.SentPerSec > 0 {
			fmt.Fprintf(&b, "↓ %s  ↑ %s\n", rate(n.RecvPerSec), rate(n.SentPerSec))
		}
		b.WriteString("\n")
		shown++
		if shown >= 8 {
			break
		}
	}
	out := strings.TrimRight(b.String(), "\n")
	if shown == 0 {
		out += "\n<i>Send /net again to measure speed.</i>"
	}
	return out
}

// RenderTop builds the /top view.
func RenderTop(procs []system.ProcInfo, by system.SortBy) string {
	var b strings.Builder
	label := "CPU"
	if by == system.SortByMem {
		label = "memory"
	}
	fmt.Fprintf(&b, "<b>🔝 Top processes by %s</b>\n<pre>", label)
	fmt.Fprintf(&b, "%-7s %5s %9s  %s\n", "PID", "CPU%", "RSS", "NAME")
	for _, p := range procs {
		name := p.Name
		if len(name) > 18 {
			name = name[:18]
		}
		fmt.Fprintf(&b, "%-7d %5.1f %9s  %s\n", p.PID, p.CPU, bytesHuman(p.MemRSS), esc(name))
	}
	b.WriteString("</pre>")
	return b.String()
}

// RenderUptime builds the /uptime view.
func RenderUptime(h system.HostInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<b>🖥 %s</b>\n\n", esc(h.Hostname))
	fmt.Fprintf(&b, "<b>OS:</b> %s %s\n", esc(h.Platform), esc(h.PlatformVersion))
	fmt.Fprintf(&b, "<b>Kernel:</b> %s (%s)\n", esc(h.KernelVersion), esc(h.KernelArch))
	fmt.Fprintf(&b, "<b>Uptime:</b> %s\n", humanDuration(h.Uptime))
	fmt.Fprintf(&b, "<b>Booted:</b> %s\n", h.BootTime.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "<b>Processes:</b> %d", h.Procs)
	return b.String()
}

// RenderContainerList builds the /docker list header.
func RenderContainerList(containers []docker.Container) string {
	if len(containers) == 0 {
		return "<i>No containers found</i>"
	}
	var b strings.Builder
	b.WriteString("<b>🐳 Containers</b>\n\n")
	for _, c := range containers {
		fmt.Fprintf(&b, "%s <b>%s</b>\n<code>%s</code> · %s\n\n",
			stateEmoji(c.State), esc(c.Name()), esc(c.Image), esc(c.Status))
	}
	return strings.TrimRight(b.String(), "\n")
}

func stateEmoji(state string) string {
	switch state {
	case "running":
		return "🟢"
	case "paused":
		return "🟡"
	case "restarting":
		return "🔵"
	default:
		return "🔴"
	}
}

// RenderStats builds the per-container stats view.
func RenderStats(name string, s *docker.Stats) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<b>📊 %s</b>\n\n", esc(name))
	fmt.Fprintf(&b, "%s <b>CPU</b> %.1f%%\n%s\n\n", indicator(s.CPUPercent), s.CPUPercent, progressBar(s.CPUPercent))
	fmt.Fprintf(&b, "%s <b>Memory</b> %s / %s\n%s\n\n",
		indicator(s.MemPercent), bytesHuman(s.MemUsage), bytesHuman(s.MemLimit), progressBar(s.MemPercent))
	fmt.Fprintf(&b, "<b>Net</b> ↓ %s  ↑ %s", bytesHuman(s.NetRx), bytesHuman(s.NetTx))
	return b.String()
}

// RenderLogs wraps container logs into an HTML pre block, trimming to fit.
func RenderLogs(name, logs string, maxLen int) string {
	logs = strings.TrimRight(logs, "\n")
	if logs == "" {
		logs = "(no output)"
	}
	header := fmt.Sprintf("<b>📜 %s</b>\n", esc(name))
	budget := maxLen - len([]rune(header)) - len([]rune("<pre></pre>"))
	runes := []rune(logs)
	escaped := esc(logs)
	if len([]rune(escaped)) > budget && budget > 1 {
		// Binary-search the longest original tail whose escaped form still fits;
		// cutting the escaped string directly could split an HTML entity.
		lo, hi := 0, len(runes)
		for lo < hi {
			mid := (lo + hi) / 2
			candidate := "…" + string(runes[mid:])
			if len([]rune(esc(candidate))) <= budget {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		logs = "…" + string(runes[lo:])
	}
	return header + "<pre>" + esc(logs) + "</pre>"
}
