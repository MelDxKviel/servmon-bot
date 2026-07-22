// Package executor runs shell commands with timeout, allowlist and output limits.
package executor

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// ErrDisabled is returned when command execution is globally disabled.
var ErrDisabled = errors.New("command execution is disabled")

// ErrNotAllowed is returned when a command is blocked by the allowlist.
var ErrNotAllowed = errors.New("command is not in the allowlist")

// Config controls executor behaviour.
type Config struct {
	Enabled       bool
	Shell         string
	Timeout       time.Duration
	Allowlist     []string
	MaxOutput     int
	MaxFileOutput int
}

// Result is the outcome of running a command.
type Result struct {
	Output        string // combined stdout+stderr, possibly truncated for display
	Full          []byte // combined output for a file, capped by MaxFileOutput
	ExitCode      int
	Duration      time.Duration
	TimedOut      bool
	Truncated     bool
	FullTruncated bool
}

// Executor runs commands according to its Config.
type Executor struct {
	cfg Config
}

// New returns an Executor.
func New(cfg Config) *Executor {
	if cfg.Shell == "" {
		cfg.Shell = "/bin/sh"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.MaxOutput <= 0 {
		cfg.MaxOutput = 8000
	}
	if cfg.MaxFileOutput <= 0 {
		cfg.MaxFileOutput = 10 << 20
	}
	if cfg.MaxFileOutput < cfg.MaxOutput {
		cfg.MaxFileOutput = cfg.MaxOutput
	}
	return &Executor{cfg: cfg}
}

// Enabled reports whether execution is allowed.
func (e *Executor) Enabled() bool { return e.cfg.Enabled }

// firstToken returns the first whitespace-separated token of a command.
func firstToken(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// allowed checks the command's first token against the allowlist.
// An empty allowlist means "no restriction".
func (e *Executor) allowed(cmd string) bool {
	if len(e.cfg.Allowlist) == 0 {
		return true
	}
	tok := firstToken(cmd)
	for _, a := range e.cfg.Allowlist {
		if strings.TrimSpace(a) == tok {
			return true
		}
	}
	return false
}

// Run executes cmd through the configured shell.
func (e *Executor) Run(ctx context.Context, cmd string) (*Result, error) {
	if !e.cfg.Enabled {
		return nil, ErrDisabled
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return nil, errors.New("empty command")
	}
	if !e.allowed(cmd) {
		return nil, ErrNotAllowed
	}

	ctx, cancel := context.WithTimeout(ctx, e.cfg.Timeout)
	defer cancel()

	buf := &limitedBuffer{limit: e.cfg.MaxFileOutput}
	c := exec.CommandContext(ctx, e.cfg.Shell, "-c", cmd)
	c.Stdout = buf
	c.Stderr = buf

	start := time.Now()
	runErr := c.Run()
	res := &Result{
		Duration: time.Since(start),
		ExitCode: 0,
	}

	if ctx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
	}

	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
	} else if runErr != nil {
		res.ExitCode = -1
	}

	full := buf.Bytes()
	res.Full = full
	res.FullTruncated = buf.truncated

	out := string(full)
	if len([]rune(out)) > e.cfg.MaxOutput {
		runes := []rune(out)
		out = string(runes[:e.cfg.MaxOutput])
		res.Truncated = true
	}
	res.Output = out

	return res, nil
}

type limitedBuffer struct {
	data      []byte
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	written := len(p)
	remaining := b.limit - len(b.data)
	if remaining <= 0 {
		b.truncated = true
		return written, nil
	}
	if len(p) > remaining {
		b.data = append(b.data, p[:remaining]...)
		b.truncated = true
	} else {
		b.data = append(b.data, p...)
	}
	return written, nil
}

func (b *limitedBuffer) Bytes() []byte { return b.data }
