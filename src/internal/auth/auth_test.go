package auth

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func newTestAuth(t *testing.T) (*Auth, *sql.DB) {
	t.Helper()
	handle, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := handle.Exec(`
		CREATE TABLE t_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			mac TEXT NOT NULL,
			username TEXT NOT NULL UNIQUE,
			token TEXT NOT NULL UNIQUE,
			created_at TEXT NOT NULL,
			expires_at TEXT NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO t_users (mac, username, token, created_at, expires_at)
	           VALUES (?, ?, ?, ?, ?)`
	rows := [][3]string{
		{"admin", "valid-token", "2099-01-01T00:00:00+00:00"},
		{"expired", "expired-token", "2020-01-02T00:00:00+00:00"},
		{"bad-date", "bad-date-token", "not-a-date"},
		{"naive", "naive-token", "2099-01-01T00:00:00"},
	}
	for i, row := range rows {
		if _, err := handle.Exec(insert, "00:00:00:00:00:0"+string(rune('0'+i)),
			row[0], row[1], "2026-01-01T00:00:00+00:00", row[2]); err != nil {
			t.Fatal(err)
		}
	}
	return New(handle), handle
}

func TestAdminToken(t *testing.T) {
	auth, _ := newTestAuth(t)
	token, err := auth.AdminToken()
	if err != nil {
		t.Fatal(err)
	}
	if token != "valid-token" {
		t.Fatalf("admin token=%q", token)
	}
}

func TestValidate(t *testing.T) {
	auth, _ := newTestAuth(t)
	valid, err := auth.Validate("valid-token")
	if err != nil || !valid {
		t.Fatalf("valid token rejected: valid=%v err=%v", valid, err)
	}
	for _, token := range []string{"expired-token", "bad-date-token", "missing", ""} {
		valid, err := auth.Validate(token)
		if err != nil || valid {
			t.Fatalf("token %q should be invalid: valid=%v err=%v", token, valid, err)
		}
	}
	if valid, err := auth.Validate("naive-token"); err != nil || !valid {
		t.Fatalf("timezone-less expiry should be treated as UTC: valid=%v err=%v", valid, err)
	}
}

func TestParseTimestamp(t *testing.T) {
	for _, value := range []string{
		"2099-01-01T00:00:00Z",
		"2099-01-01T00:00:00+00:00",
		"2099-01-01T00:00:00",
		"2099-01-01 00:00:00",
		"2099-01-01",
	} {
		if _, ok := parseTimestamp(value); !ok {
			t.Errorf("failed to parse %q", value)
		}
	}
	if _, ok := parseTimestamp(""); ok {
		t.Errorf("empty timestamp should fail")
	}
}
