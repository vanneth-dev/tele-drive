package database

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRebindPostgres(t *testing.T) {
	in := `SELECT * FROM files WHERE drive_id = ? AND name != '?' AND trashed = ?`
	want := `SELECT * FROM files WHERE drive_id = $1 AND name != '?' AND trashed = $2`
	if got := RebindPostgres(in); got != want {
		t.Fatalf("RebindPostgres mismatch:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestConfigFromEnvAndDotEnv(t *testing.T) {
	t.Setenv("DB_TYPE", "")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DB_HOST", "")
	t.Setenv("DB_PORT", "")
	t.Setenv("DB_USER", "")
	t.Setenv("DB_PASSWORD", "")
	t.Setenv("DB_NAME", "")
	t.Setenv("DB_SSLMODE", "")

	envPath := filepath.Join(t.TempDir(), ".env")
	content := "DB_TYPE=pgsql\nDB_HOST=127.0.0.1\nDB_PORT=5432\nDB_USER=tele\nDB_PASSWORD=secret\nDB_NAME=teledrive\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadDotEnv(envPath)

	cfg := ConfigFromEnv("/tmp/default.sqlite")
	if cfg.Type != DialectPostgres {
		t.Fatalf("expected DialectPostgres, got %s", cfg.Type)
	}
	if cfg.DatabaseURL != "postgres://tele:secret@127.0.0.1:5432/teledrive?sslmode=disable" {
		t.Fatalf("unexpected DatabaseURL: %s", cfg.DatabaseURL)
	}

	t.Setenv("DB_TYPE", "sqlite")
	t.Setenv("DATABASE_URL", "")
	cfgSQLite := ConfigFromEnv("/tmp/default.sqlite")
	if cfgSQLite.Type != DialectSQLite || cfgSQLite.SQLitePath != "/tmp/default.sqlite" {
		t.Fatalf("unexpected SQLite config: %+v", cfgSQLite)
	}
}
