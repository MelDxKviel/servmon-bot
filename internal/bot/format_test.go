package bot

import "testing"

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

func TestClip(t *testing.T) {
	if got := clip("hello", 10); got != "hello" {
		t.Errorf("clip no-op = %q", got)
	}
	if got := clip("hello world", 5); got != "hell…" {
		t.Errorf("clip = %q, want %q", got, "hell…")
	}
}
