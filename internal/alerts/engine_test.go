package alerts

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// capture is a Notifier that records pushed messages.
type capture struct {
	mu   sync.Mutex
	msgs []string
}

func (c *capture) notify(_ context.Context, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, text)
	return nil
}

func (c *capture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.msgs)
}

func newTestEngine(cooldown time.Duration) (*Engine, *capture) {
	cap := &capture{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := New(Config{Cooldown: cooldown}, nil, nil, cap.notify, log)
	return e, cap
}

func TestCheckActivationAndRecovery(t *testing.T) {
	e, cap := newTestEngine(time.Minute)
	ctx := context.Background()

	// First firing -> one alert.
	e.check(ctx, "cpu", "CPU", true, "95%")
	if cap.count() != 1 {
		t.Fatalf("expected 1 alert after activation, got %d", cap.count())
	}

	// Still firing within cooldown -> no new alert.
	e.check(ctx, "cpu", "CPU", true, "96%")
	if cap.count() != 1 {
		t.Fatalf("expected no repeat within cooldown, got %d", cap.count())
	}

	// Recovery -> one recovered message.
	e.check(ctx, "cpu", "CPU", false, "10%")
	if cap.count() != 2 {
		t.Fatalf("expected recovered message, got %d", cap.count())
	}

	states := e.States()
	if len(states) != 1 || states[0].Active {
		t.Fatalf("expected single inactive state, got %+v", states)
	}
}

func TestCheckCooldownExpiry(t *testing.T) {
	e, cap := newTestEngine(time.Minute)
	ctx := context.Background()

	e.check(ctx, "mem", "Memory", true, "92%")
	if cap.count() != 1 {
		t.Fatalf("expected 1 alert, got %d", cap.count())
	}

	// Backdate the last alert beyond the cooldown window.
	e.mu.Lock()
	e.states["mem"].LastAlert = time.Now().Add(-2 * time.Minute)
	e.mu.Unlock()

	e.check(ctx, "mem", "Memory", true, "93%")
	if cap.count() != 2 {
		t.Fatalf("expected re-alert after cooldown, got %d", cap.count())
	}
}

func TestCheckNoAlertWhenNeverFiring(t *testing.T) {
	e, cap := newTestEngine(time.Minute)
	e.check(context.Background(), "load", "Load", false, "0.5")
	if cap.count() != 0 {
		t.Fatalf("expected no alerts, got %d", cap.count())
	}
}
