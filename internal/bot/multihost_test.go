package bot

import (
	"strings"
	"testing"

	"servmon-bot/internal/docker"
)

func TestDockerCallbacksArePinnedToHost(t *testing.T) {
	kb := containerKeyboard([]docker.Container{{ID: "1234567890abcdef", Names: []string{"/web"}, State: "running"}}, 0, 6, "prod-1")
	found := false
	for _, row := range kb.InlineKeyboard {
		for _, button := range row {
			if strings.Contains(button.CallbackData, "stats") {
				found = true
				if button.CallbackData != "dk:prod-1:stats:1234567890ab" {
					t.Fatalf("callback = %q", button.CallbackData)
				}
			}
		}
	}
	if !found {
		t.Fatal("stats callback not found")
	}
}
