// Package auth validates t_users tokens from the shared SQLite database.
package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Auth reads admin tokens and validates user tokens.
type Auth struct {
	db *sql.DB
}

// New creates an Auth over an already-open database.
func New(db *sql.DB) *Auth { return &Auth{db: db} }

// AdminToken returns the first admin token, or an empty string if none exists.
func (a *Auth) AdminToken() (string, error) {
	var token string
	err := a.db.QueryRowContext(context.Background(),
		`SELECT token FROM t_users WHERE username = 'admin' ORDER BY id LIMIT 1`).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return token, err
}

// Validate reports whether token exists and has not expired.
func (a *Auth) Validate(token string) (bool, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return false, nil
	}
	var expiresAt string
	err := a.db.QueryRowContext(context.Background(),
		`SELECT expires_at FROM t_users WHERE token = ? LIMIT 1`, token).Scan(&expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	expires, ok := parseTimestamp(expiresAt)
	if !ok {
		return false, nil
	}
	return expires.After(time.Now().UTC()), nil
}

func parseTimestamp(value string) (time.Time, bool) {
	text := strings.TrimSpace(value)
	if text == "" {
		return time.Time{}, false
	}
	// Python's fromisoformat accepts a trailing Z and both T/space separators.
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999Z0700",
		"2006-01-02T15:04:05Z0700",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}
