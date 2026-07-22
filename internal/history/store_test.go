package history

import (
	"context"
	"testing"
	"time"

	"servmon-bot/internal/system"
)

func TestRecordAndQuery(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().Truncate(time.Second)
	if err := s.Record(context.Background(), "web", &system.Snapshot{
		TakenAt: now, CPUPercent: 42, Mem: system.MemInfo{Percent: 51},
		Disks: []system.DiskInfo{{Percent: 60, Free: 123}},
	}); err != nil {
		t.Fatal(err)
	}
	points, err := s.Query(context.Background(), "web", "cpu", now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 || points[0].Value != 42 {
		t.Fatalf("points = %#v", points)
	}
}
