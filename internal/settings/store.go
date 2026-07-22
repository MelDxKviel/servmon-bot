// Package settings persists values that can be changed from Telegram.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Thresholds contains the tunable alert thresholds for one host.
type Thresholds struct {
	CPU  float64 `json:"cpu"`
	Mem  float64 `json:"mem"`
	Disk float64 `json:"disk"`
	Load float64 `json:"load"`
}

// Data is the on-disk settings format. Host entries override Default.
type Data struct {
	Default Thresholds            `json:"default"`
	Hosts   map[string]Thresholds `json:"hosts,omitempty"`
}

// Store is a concurrency-safe settings file.
type Store struct {
	mu   sync.RWMutex
	path string
	data Data
}

// Open reads path when it exists and otherwise starts with defaults.
func Open(path string, defaults Thresholds) (*Store, error) {
	s := &Store{path: path, data: Data{Default: defaults, Hosts: make(map[string]Thresholds)}}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("decode settings: %w", err)
	}
	if s.data.Hosts == nil {
		s.data.Hosts = make(map[string]Thresholds)
	}
	return s, nil
}

// ForHost returns host-specific thresholds or the default values.
func (s *Store) ForHost(hostID string) Thresholds {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.data.Hosts[hostID]; ok {
		return v
	}
	return s.data.Default
}

// Default returns the global default thresholds.
func (s *Store) Default() Thresholds {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.Default
}

// Set updates one threshold. Empty hostID changes the default.
func (s *Store) Set(hostID, name string, value float64) error {
	if value < 0 {
		return fmt.Errorf("threshold cannot be negative")
	}
	if name != "load" && value > 100 {
		return fmt.Errorf("%s threshold must be between 0 and 100", name)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.data.Default
	if hostID != "" {
		if current, ok := s.data.Hosts[hostID]; ok {
			v = current
		}
	}
	switch name {
	case "cpu":
		v.CPU = value
	case "mem":
		v.Mem = value
	case "disk":
		v.Disk = value
	case "load":
		v.Load = value
	default:
		return fmt.Errorf("unknown threshold %q", name)
	}
	if hostID == "" {
		s.data.Default = v
	} else {
		s.data.Hosts[hostID] = v
	}
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	if dir := filepath.Dir(s.path); dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create settings directory: %w", err)
		}
	}
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		// Windows does not replace an existing destination with Rename.
		if removeErr := os.Remove(s.path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			return fmt.Errorf("replace settings: %w", err)
		}
		if err := os.Rename(tmp, s.path); err != nil {
			return fmt.Errorf("replace settings: %w", err)
		}
	}
	return nil
}
