package config

import (
	"strings"
	"testing"
)

func clearRequiredEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"ROLE", "BOT_TOKEN", "ADMIN_IDS", "AGENT_TOKEN", "TELEGRAM_MODE", "WEBHOOK_URL", "WEBHOOK_SECRET"} {
		t.Setenv(key, "")
	}
}

func TestAgentDoesNotRequireTelegram(t *testing.T) {
	clearRequiredEnv(t)
	t.Setenv("ROLE", "agent")
	t.Setenv("AGENT_TOKEN", "0123456789abcdef")
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
}

func TestStandaloneRequiresTelegram(t *testing.T) {
	clearRequiredEnv(t)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "BOT_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func TestWebhookRequiresSecret(t *testing.T) {
	clearRequiredEnv(t)
	t.Setenv("BOT_TOKEN", "token")
	t.Setenv("ADMIN_IDS", "1")
	t.Setenv("TELEGRAM_MODE", "webhook")
	t.Setenv("WEBHOOK_URL", "https://example.test/telegram/webhook")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "WEBHOOK_SECRET") {
		t.Fatalf("err = %v", err)
	}
}
