package bot

import (
	"html"
	"strings"
	"testing"
)

func TestProgressBar(t *testing.T) {
	cases := map[float64]string{
		0:   "[░░░░░░░░░░] 0%",
		80:  "[████████░░] 80%",
		100: "[██████████] 100%",
		150: "[██████████] 100%", // clamped
		-5:  "[░░░░░░░░░░] 0%",   // clamped
	}
	for pct, want := range cases {
		if got := progressBar(pct); got != want {
			t.Errorf("progressBar(%v) = %q, want %q", pct, got, want)
		}
	}
}

func TestEsc(t *testing.T) {
	if got := esc("<b>&"); got != "&lt;b&gt;&amp;" {
		t.Errorf("esc = %q", got)
	}
}

func TestIndicator(t *testing.T) {
	if indicator(95) != "🔴" || indicator(80) != "🟡" || indicator(10) != "🟢" {
		t.Errorf("indicator thresholds wrong: %s %s %s", indicator(95), indicator(80), indicator(10))
	}
}

func TestBytesHuman(t *testing.T) {
	cases := map[uint64]string{
		0:                  "0 B",
		512:                "512 B",
		1024:               "1.0 KiB",
		1536:               "1.5 KiB",
		1024 * 1024:        "1.0 MiB",
		1024 * 1024 * 1024: "1.0 GiB",
	}
	for in, want := range cases {
		if got := bytesHuman(in); got != want {
			t.Errorf("bytesHuman(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderLogsKeepsValidEntitiesWithinLimit(t *testing.T) {
	got := RenderLogs("web", strings.Repeat("<&", 100), 80)
	if len([]rune(got)) > 80 {
		t.Fatalf("rendered length = %d", len([]rune(got)))
	}
	if strings.Contains(html.UnescapeString(got), "&amp") {
		t.Fatalf("split entity in %q", got)
	}
	if !strings.HasSuffix(got, "</pre>") {
		t.Fatalf("unclosed pre in %q", got)
	}
}
