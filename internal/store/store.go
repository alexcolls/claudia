// Package store keeps everything Claudia remembers in SQLite. It's the only package that
// knows SQL, and the only one that sees credentials encrypted.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// Store is an open database, with the key that decrypts its credentials.
type Store struct {
	db  *sql.DB
	key []byte
}

// Open opens the database in dir, creating it along with its key on first start.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	db, err := openDB(filepath.Join(dir, "claudia.db"))
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if s.key, err = loadKey(filepath.Join(dir, "master.key")); err == nil {
		err = s.seedPrices()
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	// ponytail: one connection serialises all DB access. Enough for one process
	// and a few dozen agents; never hold rows open across another query.
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		return nil, errors.Join(fmt.Errorf("schema: %w", err), db.Close())
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	// Databases from v0.3 don't have this column.
	_, err := db.Exec(`ALTER TABLE agents ADD COLUMN account TEXT NOT NULL DEFAULT ''`)
	if err != nil && strings.Contains(err.Error(), "duplicate column") {
		return nil
	}
	return err
}

func now() int64 { return time.Now().Unix() }

// scanner is a sql.Row or sql.Rows.
type scanner interface{ Scan(dest ...any) error }

// collect reads every row through scan. It returns an empty slice rather than nil, so an
// empty list reaches the API as [] and not null.
func collect[T any](db *sql.DB, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// nullID stores a missing reference as NULL.
func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// Settings the rest of Claudia reads and writes.
const (
	SettingPasswordHash     = "password_hash"
	SettingSessionKey       = "session_key"
	SettingQueuePaused      = "queue_paused" // "1" while paused
	SettingBudgetDailyUSD   = "budget_daily_usd"
	SettingBudgetMonthlyUSD = "budget_monthly_usd"
	SettingWebhookURL       = "webhook_url"

	settingPricesSeeded = "prices_seeded"
)

// Setting returns a setting, or "" if it isn't set.
func (s *Store) Setting(key string) string {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("setting %s: %v", key, err)
	}
	return v
}

// SettingFloat returns a numeric setting, or 0 if it isn't set.
func (s *Store) SettingFloat(key string) float64 {
	f, _ := strconv.ParseFloat(s.Setting(key), 64) // "" and junk both mean not set
	return f
}

// SetSetting saves a setting.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
