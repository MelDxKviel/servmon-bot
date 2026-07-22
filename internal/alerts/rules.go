package alerts

import (
	"html"
	"time"
)

// esc HTML-escapes a string for Telegram's HTML parse mode.
func esc(s string) string { return html.EscapeString(s) }

// RuleState is the tracked status of a single alert rule.
type RuleState struct {
	HostID    string    // monitored host; empty for legacy/local-only rules
	Key       string    // stable identifier, e.g. "cpu", "disk:/", "container:web"
	Title     string    // human readable label
	Active    bool      // currently firing
	Detail    string    // last observed detail (e.g. "94%")
	Since     time.Time // when the current state began
	LastAlert time.Time // last time an alert was pushed
}
