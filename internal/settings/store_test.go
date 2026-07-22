package settings

import (
	"path/filepath"
	"testing"
)

func TestStorePersistsHostOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	defaults := Thresholds{CPU: 90, Mem: 91, Disk: 92}
	s, err := Open(path, defaults)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("web", "cpu", 75); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(path, defaults)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.ForHost("web").CPU; got != 75 {
		t.Fatalf("CPU = %v, want 75", got)
	}
	if got := reloaded.ForHost("db").CPU; got != 90 {
		t.Fatalf("default CPU = %v, want 90", got)
	}
}
