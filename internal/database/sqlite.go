package database

import (
	"bufio"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type Dialect string

const (
	DialectSQLite   Dialect = "sqlite"
	DialectPostgres Dialect = "postgres"
)

type Config struct {
	Type        Dialect
	DatabaseURL string
	SQLitePath  string
}

type DB struct {
	*sql.DB
	Dialect Dialect
}

func LoadDotEnv(paths ...string) {
	if len(paths) == 0 {
		paths = []string{".env"}
	}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "export ")
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key := strings.TrimSpace(k)
			val := strings.TrimSpace(v)
			if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
				val = val[1 : len(val)-1]
			}
			if key != "" && os.Getenv(key) == "" {
				_ = os.Setenv(key, val)
			}
		}
		f.Close()
	}
}

func ConfigFromEnv(defaultSQLitePath string) Config {
	rawType := strings.ToLower(strings.TrimSpace(os.Getenv("DB_TYPE")))
	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))

	dialect := DialectSQLite
	switch rawType {
	case "postgres", "postgresql", "pgsql", "pg":
		dialect = DialectPostgres
	case "", "sqlite", "sqlite3":
		if strings.HasPrefix(dbURL, "postgres://") || strings.HasPrefix(dbURL, "postgresql://") {
			dialect = DialectPostgres
		} else {
			dialect = DialectSQLite
		}
	}

	if dialect == DialectPostgres && dbURL == "" {
		host := envOr("DB_HOST", "127.0.0.1")
		port := envOr("DB_PORT", "5432")
		user := envOr("DB_USER", "postgres")
		pass := os.Getenv("DB_PASSWORD")
		name := envOr("DB_NAME", "teledrive")
		ssl := envOr("DB_SSLMODE", "disable")
		u := &url.URL{
			Scheme:   "postgres",
			User:     url.UserPassword(user, pass),
			Host:     fmt.Sprintf("%s:%s", host, port),
			Path:     "/" + name,
			RawQuery: "sslmode=" + url.QueryEscape(ssl),
		}
		dbURL = u.String()
	}

	sqlitePath := defaultSQLitePath
	if dialect == DialectSQLite && dbURL != "" {
		sqlitePath = dbURL
	}

	return Config{
		Type:        dialect,
		DatabaseURL: dbURL,
		SQLitePath:  sqlitePath,
	}
}

func Open(dbPath string) (*DB, error) {
	return OpenWithConfig(Config{Type: DialectSQLite, SQLitePath: dbPath})
}

func OpenWithConfig(cfg Config) (*DB, error) {
	switch cfg.Type {
	case DialectPostgres:
		if cfg.DatabaseURL == "" {
			return nil, fmt.Errorf("DATABASE_URL is required when DB_TYPE=pgsql")
		}
		raw, err := sql.Open("pgx", cfg.DatabaseURL)
		if err != nil {
			return nil, err
		}
		raw.SetMaxOpenConns(10)
		if err := raw.Ping(); err != nil {
			raw.Close()
			return nil, fmt.Errorf("postgres connection failed: %w", err)
		}
		db := &DB{DB: raw, Dialect: DialectPostgres}
		if err := migrate(db); err != nil {
			raw.Close()
			return nil, err
		}
		return db, nil

	default:
		if err := os.MkdirAll(filepath.Dir(cfg.SQLitePath), 0o700); err != nil {
			return nil, err
		}
		dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)", cfg.SQLitePath)
		raw, err := sql.Open("sqlite", dsn)
		if err != nil {
			return nil, err
		}
		raw.SetMaxOpenConns(1)
		if err := raw.Ping(); err != nil {
			raw.Close()
			return nil, err
		}
		db := &DB{DB: raw, Dialect: DialectSQLite}
		if err := migrate(db); err != nil {
			raw.Close()
			return nil, err
		}
		return db, nil
	}
}

func (db *DB) Rebind(query string) string {
	if db.Dialect != DialectPostgres {
		return query
	}
	return RebindPostgres(query)
}

func RebindPostgres(query string) string {
	var b strings.Builder
	b.Grow(len(query) + 16)
	argIdx := 1
	inSingle := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' {
			inSingle = !inSingle
			b.WriteByte(ch)
			continue
		}
		if ch == '?' && !inSingle {
			fmt.Fprintf(&b, "$%d", argIdx)
			argIdx++
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func (db *DB) Exec(query string, args ...any) (sql.Result, error) {
	return db.DB.Exec(db.Rebind(query), args...)
}

func (db *DB) Query(query string, args ...any) (*sql.Rows, error) {
	return db.DB.Query(db.Rebind(query), args...)
}

func (db *DB) QueryRow(query string, args ...any) *sql.Row {
	return db.DB.QueryRow(db.Rebind(query), args...)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func migrate(db *DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS drives (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			channel_id TEXT NOT NULL UNIQUE,
			encrypted INTEGER NOT NULL DEFAULT 0,
			max_file_size BIGINT NOT NULL DEFAULT 2000000000,
			chunk_size BIGINT NOT NULL DEFAULT 536870912,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS files (
			id TEXT PRIMARY KEY,
			drive_id TEXT NOT NULL REFERENCES drives(id) ON DELETE CASCADE,
			parent_path TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			full_path TEXT NOT NULL,
			is_folder INTEGER NOT NULL DEFAULT 0,
			size BIGINT NOT NULL DEFAULT 0,
			hash TEXT NOT NULL DEFAULT '',
			mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
			current_version_id TEXT NOT NULL DEFAULT '',
			trashed INTEGER NOT NULL DEFAULT 0,
			trashed_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(drive_id, full_path, trashed)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_files_drive_parent ON files(drive_id, parent_path, trashed);`,
		`CREATE INDEX IF NOT EXISTS idx_files_drive_path ON files(drive_id, full_path);`,
		`CREATE TABLE IF NOT EXISTS file_versions (
			id TEXT PRIMARY KEY,
			file_id TEXT NOT NULL REFERENCES files(id) ON DELETE CASCADE,
			drive_id TEXT NOT NULL REFERENCES drives(id) ON DELETE CASCADE,
			version_num INTEGER NOT NULL,
			size BIGINT NOT NULL,
			hash TEXT NOT NULL,
			encrypted INTEGER NOT NULL DEFAULT 0,
			chunks_json TEXT NOT NULL,
			remote_manifest_key TEXT NOT NULL UNIQUE,
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_versions_file ON file_versions(file_id, version_num DESC);`,
		`CREATE TABLE IF NOT EXISTS chunks (
			drive_id TEXT NOT NULL REFERENCES drives(id) ON DELETE CASCADE,
			hash TEXT NOT NULL,
			encrypted INTEGER NOT NULL DEFAULT 0,
			object_key TEXT NOT NULL,
			size BIGINT NOT NULL,
			message_id INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			PRIMARY KEY (drive_id, hash, encrypted)
		);`,
		`CREATE TABLE IF NOT EXISTS backup_folders (
			id TEXT PRIMARY KEY,
			drive_id TEXT NOT NULL REFERENCES drives(id) ON DELETE CASCADE,
			local_path TEXT NOT NULL UNIQUE,
			remote_prefix TEXT NOT NULL DEFAULT '',
			sync_mode TEXT NOT NULL DEFAULT 'bidirectional',
			schedule_interval_sec INTEGER NOT NULL DEFAULT 300,
			exclusions_json TEXT NOT NULL DEFAULT '[]',
			enabled INTEGER NOT NULL DEFAULT 1,
			last_sync_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS backup_sync_state (
			folder_id TEXT NOT NULL REFERENCES backup_folders(id) ON DELETE CASCADE,
			rel_path TEXT NOT NULL,
			last_hash TEXT NOT NULL,
			last_version_id TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL,
			PRIMARY KEY (folder_id, rel_path)
		);`,
		`CREATE TABLE IF NOT EXISTS s3_keys (
			access_key_id TEXT PRIMARY KEY,
			label TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			revoked_at TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE TABLE IF NOT EXISTS s3_multipart_uploads (
			upload_id TEXT PRIMARY KEY,
			bucket TEXT NOT NULL,
			object_key TEXT NOT NULL,
			content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS s3_multipart_parts (
			upload_id TEXT NOT NULL REFERENCES s3_multipart_uploads(upload_id) ON DELETE CASCADE,
			part_number INTEGER NOT NULL,
			etag TEXT NOT NULL,
			size BIGINT NOT NULL,
			temp_path TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (upload_id, part_number)
		);`,
		`CREATE TABLE IF NOT EXISTS app_config (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS agent_access_groups (
			id TEXT PRIMARY KEY,
			drive_id TEXT NOT NULL REFERENCES drives(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			source_type TEXT NOT NULL DEFAULT 'drive',
			telegram_group_id TEXT NOT NULL DEFAULT '',
			telegram_group_title TEXT NOT NULL DEFAULT '',
			prefixes_json TEXT NOT NULL DEFAULT '[]',
			file_filter TEXT NOT NULL DEFAULT 'all',
			max_files INTEGER NOT NULL DEFAULT 50,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS agent_chat_messages (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL REFERENCES agent_access_groups(id) ON DELETE CASCADE,
			agent_cli TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			staged_files_json TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_agent_messages_group ON agent_chat_messages(group_id, created_at ASC);`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("migration failed: %w", err)
		}
	}
	// Idempotent column additions for existing databases upgraded to bidirectional sync / Telegram group access.
	alterStmts := []string{
		`ALTER TABLE backup_folders ADD COLUMN remote_prefix TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE backup_folders ADD COLUMN sync_mode TEXT NOT NULL DEFAULT 'bidirectional'`,
		`ALTER TABLE agent_access_groups ADD COLUMN source_type TEXT NOT NULL DEFAULT 'drive'`,
		`ALTER TABLE agent_access_groups ADD COLUMN telegram_group_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_access_groups ADD COLUMN telegram_group_title TEXT NOT NULL DEFAULT ''`,
	}
	for _, stmt := range alterStmts {
		_, _ = db.Exec(stmt)
	}
	return nil
}
