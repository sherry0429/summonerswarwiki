// Package db opens the SQLite database shared by the store and auth layers.
package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// SchemaVersion is the database schema version embedded in the seed database
// and checked when opening a runtime data file.
const SchemaVersion = 1

// OpenReadOnly opens an existing SQLite database without allowing writes.
func OpenReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Set("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	handle, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	handle.SetMaxOpenConns(8)
	if err := handle.Ping(); err != nil {
		handle.Close()
		return nil, fmt.Errorf("open sqlite %s: %w", abs, err)
	}
	return handle, nil
}

// Open opens an existing SQLite database read-write for the Go server. Foreign
// keys are enabled on every connection so admin deletes cascade correctly.
func Open(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	q := url.Values{}
	q.Set("mode", "rw")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	u.RawQuery = q.Encode()
	handle, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	handle.SetMaxOpenConns(8)
	handle.SetMaxIdleConns(8)
	if err := handle.Ping(); err != nil {
		handle.Close()
		return nil, fmt.Errorf("open sqlite %s: %w", abs, err)
	}
	return handle, nil
}

// UserVersion returns the SQLite user_version pragma.
func UserVersion(handle *sql.DB) (int, error) {
	var version int
	if err := handle.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}
