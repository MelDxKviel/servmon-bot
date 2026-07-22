// Package config loads and validates configuration from the environment.
package config

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config holds all runtime configuration, populated from environment variables.
type Config struct {
	// Runtime role. standalone runs the Telegram bot against the local host,
	// hub runs it against agents from HostsFile, agent only exposes the API.
	Role     string `env:"ROLE" envDefault:"standalone"`
	NodeID   string `env:"NODE_ID" envDefault:"local"`
	NodeName string `env:"NODE_NAME"`

	// Telegram
	BotToken       string  `env:"BOT_TOKEN"`
	AdminIDs       []int64 `env:"ADMIN_IDS" envSeparator:","`
	AlertChatID    int64   `env:"ALERT_CHAT_ID"`
	TelegramMode   string  `env:"TELEGRAM_MODE" envDefault:"polling"`
	WebhookURL     string  `env:"WEBHOOK_URL"`
	WebhookListen  string  `env:"WEBHOOK_LISTEN" envDefault:":8443"`
	WebhookPath    string  `env:"WEBHOOK_PATH" envDefault:"/telegram/webhook"`
	WebhookSecret  string  `env:"WEBHOOK_SECRET"`
	WebhookTLSCert string  `env:"WEBHOOK_TLS_CERT"`
	WebhookTLSKey  string  `env:"WEBHOOK_TLS_KEY"`

	// Multi-host hub and agent transport.
	HostsFile           string        `env:"HOSTS_FILE" envDefault:"hosts.json"`
	HubIncludeLocal     bool          `env:"HUB_INCLUDE_LOCAL" envDefault:"false"`
	AgentListen         string        `env:"AGENT_LISTEN" envDefault:"127.0.0.1:9080"`
	AgentToken          string        `env:"AGENT_TOKEN"`
	AgentTLSCert        string        `env:"AGENT_TLS_CERT"`
	AgentTLSKey         string        `env:"AGENT_TLS_KEY"`
	AgentRequestTimeout time.Duration `env:"AGENT_REQUEST_TIMEOUT" envDefault:"15s"`

	// Alerting
	PollInterval    time.Duration `env:"POLL_INTERVAL" envDefault:"60s"`
	CPUThreshold    float64       `env:"CPU_THRESHOLD" envDefault:"90"`
	MemThreshold    float64       `env:"MEM_THRESHOLD" envDefault:"90"`
	DiskThreshold   float64       `env:"DISK_THRESHOLD" envDefault:"90"`
	LoadThreshold   float64       `env:"LOAD_THRESHOLD" envDefault:"0"`
	AlertCooldown   time.Duration `env:"ALERT_COOLDOWN" envDefault:"15m"`
	WatchContainers []string      `env:"WATCH_CONTAINERS" envSeparator:","`
	WatchServices   []string      `env:"WATCH_SERVICES" envSeparator:","`

	// Command execution
	ExecEnabled       bool          `env:"EXEC_ENABLED" envDefault:"false"`
	ExecTimeout       time.Duration `env:"EXEC_TIMEOUT" envDefault:"30s"`
	ExecShell         string        `env:"EXEC_SHELL" envDefault:"/bin/sh"`
	ExecAllowlist     []string      `env:"EXEC_ALLOWLIST" envSeparator:","`
	ExecMaxOutput     int           `env:"EXEC_MAX_OUTPUT" envDefault:"8000"`
	ExecMaxFileOutput int           `env:"EXEC_MAX_FILE_OUTPUT" envDefault:"10485760"`

	// Docker
	DockerEnabled    bool   `env:"DOCKER_ENABLED" envDefault:"true"`
	DockerSocket     string `env:"DOCKER_SOCKET" envDefault:"/var/run/docker.sock"`
	DockerAPIVersion string `env:"DOCKER_API_VERSION" envDefault:"v1.43"`
	DockerPageSize   int    `env:"DOCKER_PAGE_SIZE" envDefault:"6"`

	// systemd service monitoring and optional control.
	SystemdEnabled        bool `env:"SYSTEMD_ENABLED" envDefault:"true"`
	ServiceControlEnabled bool `env:"SERVICE_CONTROL_ENABLED" envDefault:"false"`

	// Persistent settings and metric history.
	SettingsFile     string        `env:"SETTINGS_FILE" envDefault:"servmon-settings.json"`
	HistoryEnabled   bool          `env:"HISTORY_ENABLED" envDefault:"true"`
	HistoryDB        string        `env:"HISTORY_DB" envDefault:"servmon.db"`
	HistoryInterval  time.Duration `env:"HISTORY_INTERVAL" envDefault:"5m"`
	HistoryRetention time.Duration `env:"HISTORY_RETENTION" envDefault:"720h"`

	// Scheduled maintenance checks.
	ChecksEnabled       bool          `env:"CHECKS_ENABLED" envDefault:"true"`
	CheckInterval       time.Duration `env:"CHECK_INTERVAL" envDefault:"24h"`
	PackageCheckCommand string        `env:"PACKAGE_CHECK_COMMAND"`
	DiskFreeMinGB       float64       `env:"DISK_FREE_MIN_GB" envDefault:"5"`

	// gopsutil host paths (for running inside a container)
	HostProc string `env:"HOST_PROC"`
	HostSys  string `env:"HOST_SYS"`

	// Logging
	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`
}

// Load parses the environment into a Config and validates it.
func Load() (*Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return nil, fmt.Errorf("parse env: %w", err)
	}

	cfg.Role = strings.ToLower(strings.TrimSpace(cfg.Role))
	if cfg.Role != "standalone" && cfg.Role != "hub" && cfg.Role != "agent" {
		return nil, fmt.Errorf("ROLE must be standalone, hub, or agent")
	}
	if cfg.Role != "agent" {
		if strings.TrimSpace(cfg.BotToken) == "" {
			return nil, fmt.Errorf("BOT_TOKEN is required for role %s", cfg.Role)
		}
		if len(cfg.AdminIDs) == 0 {
			return nil, fmt.Errorf("ADMIN_IDS must contain at least one user ID for role %s", cfg.Role)
		}
	}
	if cfg.AlertChatID == 0 && len(cfg.AdminIDs) > 0 {
		cfg.AlertChatID = cfg.AdminIDs[0]
	}
	if cfg.Role == "agent" && len(strings.TrimSpace(cfg.AgentToken)) < 16 {
		return nil, fmt.Errorf("AGENT_TOKEN must contain at least 16 characters in agent mode")
	}
	if (cfg.AgentTLSCert == "") != (cfg.AgentTLSKey == "") {
		return nil, fmt.Errorf("AGENT_TLS_CERT and AGENT_TLS_KEY must be set together")
	}
	if (cfg.WebhookTLSCert == "") != (cfg.WebhookTLSKey == "") {
		return nil, fmt.Errorf("WEBHOOK_TLS_CERT and WEBHOOK_TLS_KEY must be set together")
	}
	cfg.TelegramMode = strings.ToLower(strings.TrimSpace(cfg.TelegramMode))
	if cfg.TelegramMode != "polling" && cfg.TelegramMode != "webhook" {
		return nil, fmt.Errorf("TELEGRAM_MODE must be polling or webhook")
	}
	if cfg.Role != "agent" && cfg.TelegramMode == "webhook" && cfg.WebhookURL == "" {
		return nil, fmt.Errorf("WEBHOOK_URL is required in webhook mode")
	}
	if cfg.Role != "agent" && cfg.TelegramMode == "webhook" && len(cfg.WebhookSecret) < 16 {
		return nil, fmt.Errorf("WEBHOOK_SECRET must contain at least 16 characters in webhook mode")
	}
	if cfg.DockerPageSize < 1 || cfg.DockerPageSize > 20 {
		return nil, fmt.Errorf("DOCKER_PAGE_SIZE must be between 1 and 20")
	}
	if cfg.HistoryInterval <= 0 || cfg.HistoryRetention <= 0 {
		return nil, fmt.Errorf("history interval and retention must be positive")
	}

	// gopsutil reads these from the process environment, so propagate them.
	if cfg.HostProc != "" {
		_ = os.Setenv("HOST_PROC", cfg.HostProc)
	}
	if cfg.HostSys != "" {
		_ = os.Setenv("HOST_SYS", cfg.HostSys)
	}

	return &cfg, nil
}

// IsAdmin reports whether the given user ID is in the allowlist.
func (c *Config) IsAdmin(id int64) bool {
	for _, a := range c.AdminIDs {
		if a == id {
			return true
		}
	}
	return false
}

// SlogLevel maps the configured log level string to a slog.Level.
func (c *Config) SlogLevel() slog.Level {
	switch strings.ToLower(c.LogLevel) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
