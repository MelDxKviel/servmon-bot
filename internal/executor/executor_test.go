package executor

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// testShell finds a POSIX shell or skips the test (e.g. on bare Windows).
func testShell(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executor tests require a native POSIX host")
	}
	for _, s := range []string{"sh", "bash"} {
		if p, err := exec.LookPath(s); err == nil {
			return p
		}
	}
	t.Skip("no POSIX shell available")
	return ""
}

func TestRunEcho(t *testing.T) {
	sh := testShell(t)
	e := New(Config{Enabled: true, Shell: sh, Timeout: 5 * time.Second, MaxOutput: 8000})
	res, err := e.Run(context.Background(), "echo hello")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Errorf("exit code = %d", res.ExitCode)
	}
	if res.Output != "hello\n" {
		t.Errorf("output = %q", res.Output)
	}
}

func TestRunExitCode(t *testing.T) {
	sh := testShell(t)
	e := New(Config{Enabled: true, Shell: sh, Timeout: 5 * time.Second})
	res, err := e.Run(context.Background(), "exit 3")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 {
		t.Errorf("exit code = %d, want 3", res.ExitCode)
	}
}

func TestRunTimeout(t *testing.T) {
	sh := testShell(t)
	e := New(Config{Enabled: true, Shell: sh, Timeout: 100 * time.Millisecond})
	res, err := e.Run(context.Background(), "sleep 5")
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut {
		t.Errorf("expected TimedOut=true")
	}
}

func TestRunTruncation(t *testing.T) {
	sh := testShell(t)
	e := New(Config{Enabled: true, Shell: sh, Timeout: 5 * time.Second, MaxOutput: 5})
	res, err := e.Run(context.Background(), "printf 0123456789")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated {
		t.Errorf("expected Truncated=true")
	}
	if len([]rune(res.Output)) != 5 {
		t.Errorf("output len = %d, want 5", len([]rune(res.Output)))
	}
	if string(res.Full) != "0123456789" {
		t.Errorf("full = %q", res.Full)
	}
}

func TestRunDisabled(t *testing.T) {
	e := New(Config{Enabled: false, Shell: "/bin/sh"})
	if _, err := e.Run(context.Background(), "echo hi"); !errors.Is(err, ErrDisabled) {
		t.Errorf("err = %v, want ErrDisabled", err)
	}
}

func TestRunAllowlist(t *testing.T) {
	e := New(Config{Enabled: true, Shell: "/bin/sh", Allowlist: []string{"echo"}})
	if _, err := e.Run(context.Background(), "ls -la"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("err = %v, want ErrNotAllowed", err)
	}
	// Allowed command passes the check (may still skip if no shell).
	sh := testShell(t)
	e2 := New(Config{Enabled: true, Shell: sh, Allowlist: []string{"echo"}, Timeout: 5 * time.Second})
	if _, err := e2.Run(context.Background(), "echo ok"); err != nil {
		t.Errorf("allowed command rejected: %v", err)
	}
}

func TestLimitedBufferCapsMemory(t *testing.T) {
	b := &limitedBuffer{limit: 4}
	if n, err := b.Write([]byte("abcdefgh")); err != nil || n != 8 {
		t.Fatalf("write = %d, %v", n, err)
	}
	if string(b.Bytes()) != "abcd" || !b.truncated {
		t.Fatalf("buffer = %q, truncated=%v", b.Bytes(), b.truncated)
	}
}
