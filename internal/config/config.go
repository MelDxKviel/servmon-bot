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
	// Telegram
	BotToken    string  `env:"BOT_TOKEN,required"`
	AdminIDs    []int64 `env:"ADMIN_IDS,required" envSeparator:","`
	AlertChatID int64   `env:"ALERT_CHAT_ID"`

	// Alerting
	PollInterval    time.Duration `env:"POLL_INTERVAL" envDefault:"60s"`
	CPUThreshold    float64       `env:"CPU_THRESHOLD" envDefault:"90"`
	MemThreshold    float64       `env:"MEM_THRESHOLD" envDefault:"90"`
	DiskThreshold   float64       `env:"DISK_THRESHOLD" envDefault:"90"`
	LoadThreshold   float64       `env:"LOAD_THRESHOLD" envDefault:"0"`
	AlertCooldown   time.Duration `env:"ALERT_COOLDOWN" envDefault:"15m"`
	WatchContainers []string      `env:"WATCH_CONTAINERS" envSeparator:","`

	// Command execution
	ExecEnabled   bool          `env:"EXEC_ENABLED" envDefault:"false"`
	ExecTimeout   time.Duration `env:"EXEC_TIMEOUT" envDefault:"30s"`
	ExecShell     string        `env:"EXEC_SHELL" envDefault:"/bin/sh"`
	ExecAllowlist []string      `env:"EXEC_ALLOWLIST" envSeparator:","`
	ExecMaxOutput int           `env:"EXEC_MAX_OUTPUT" envDefault:"8000"`

	// Docker
	DockerEnabled    bool   `env:"DOCKER_ENABLED" envDefault:"true"`
	DockerSocket     string `env:"DOCKER_SOCKET" envDefault:"/var/run/docker.sock"`
	DockerAPIVersion string `env:"DOCKER_API_VERSION" envDefault:"v1.43"`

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

	if len(cfg.AdminIDs) == 0 {
		return nil, fmt.Errorf("ADMIN_IDS must contain at least one user ID")
	}
	if cfg.AlertChatID == 0 {
		cfg.AlertChatID = cfg.AdminIDs[0]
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
