// Package history stores compact metric samples in SQLite for trends/charts.
package history

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"servmon-bot/internal/system"

	_ "modernc.org/sqlite"
)

// Point is one chartable value.
type Point struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

// Store owns the SQLite metric history.
type Store struct {
	db *sql.DB
}

// Open initializes a SQLite history database.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("empty history database path")
	}
	if path != ":memory:" {
		path = filepath.Clean(path)
		if dir := filepath.Dir(path); dir != "." {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("create history directory: %w", err)
			}
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open history: %w", err)
	}
	db.SetMaxOpenConns(1)
	statements := []string{
		`PRAGMA busy_timeout = 5000`,
		`PRAGMA journal_mode = WAL`,
		`CREATE TABLE IF NOT EXISTS metric_samples (
			host_id TEXT NOT NULL,
			taken_at INTEGER NOT NULL,
			cpu REAL NOT NULL,
			mem REAL NOT NULL,
			load1 REAL NOT NULL,
			disk_max REAL NOT NULL,
			disk_free_bytes INTEGER NOT NULL,
			PRIMARY KEY (host_id, taken_at)
		)`,
		`CREATE INDEX IF NOT EXISTS metric_samples_time ON metric_samples(taken_at)`,
	}
	for _, stmt := range statements {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, fmt.Errorf("initialize history: %w", err)
		}
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Record persists a host snapshot.
func (s *Store) Record(ctx context.Context, hostID string, snap *system.Snapshot) error {
	diskMax := 0.0
	free := uint64(math.MaxUint64)
	for _, d := range snap.Disks {
		if d.Percent > diskMax {
			diskMax = d.Percent
		}
		if d.Free < free {
			free = d.Free
		}
	}
	if free == math.MaxUint64 {
		free = 0
	}
	at := snap.TakenAt
	if at.IsZero() {
		at = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO metric_samples
		(host_id, taken_at, cpu, mem, load1, disk_max, disk_free_bytes)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		hostID, at.Unix(), snap.CPUPercent, snap.Mem.Percent, snap.Load.Load1, diskMax, free)
	return err
}

// Query returns values since the requested time. Metric is one of cpu, mem,
// load, disk, or disk_free.
func (s *Store) Query(ctx context.Context, hostID, metric string, since time.Time) ([]Point, error) {
	column := map[string]string{
		"cpu":       "cpu",
		"mem":       "mem",
		"load":      "load1",
		"disk":      "disk_max",
		"disk_free": "disk_free_bytes",
	}[metric]
	if column == "" {
		return nil, fmt.Errorf("unsupported history metric %q", metric)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT taken_at, `+column+`
		FROM metric_samples WHERE host_id = ? AND taken_at >= ? ORDER BY taken_at LIMIT 10000`,
		hostID, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Point
	for rows.Next() {
		var unix int64
		var value float64
		if err := rows.Scan(&unix, &value); err != nil {
			return nil, err
		}
		out = append(out, Point{At: time.Unix(unix, 0), Value: value})
	}
	return out, rows.Err()
}

// Prune deletes samples older than retention.
func (s *Store) Prune(ctx context.Context, retention time.Duration) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM metric_samples WHERE taken_at < ?`, time.Now().Add(-retention).Unix())
	return err
}

// Hosts returns IDs that have at least one sample.
func (s *Store) Hosts(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT host_id FROM metric_samples ORDER BY host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
