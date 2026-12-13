package database

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

func Open(dbPath string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS drives (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			channel_id TEXT NOT NULL UNIQUE,
			encrypted INTEGER NOT NULL DEFAULT 0,
			max_file_size INTEGER NOT NULL DEFAULT 2000000000,
			chunk_size INTEGER NOT NULL DEFAULT 536870912,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS files (
			id TEXT PRIMARY KEY,
			drive_id TEXT NOT NULL REFERENCES drives(id) ON DELETE CASCADE,
			parent_path TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			full_path TEXT NOT NULL,
			is_folder INTEGER NOT NULL DEFAULT 0,
			size INTEGER NOT NULL DEFAULT 0,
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
			size INTEGER NOT NULL,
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
			size INTEGER NOT NULL,
			message_id INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			PRIMARY KEY (drive_id, hash, encrypted)
		);`,
		`CREATE TABLE IF NOT EXISTS backup_folders (
			id TEXT PRIMARY KEY,
			drive_id TEXT NOT NULL REFERENCES drives(id) ON DELETE CASCADE,
			local_path TEXT NOT NULL UNIQUE,
			schedule_interval_sec INTEGER NOT NULL DEFAULT 300,
			exclusions_json TEXT NOT NULL DEFAULT '[]',
			enabled INTEGER NOT NULL DEFAULT 1,
			last_sync_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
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
			size INTEGER NOT NULL,
			temp_path TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (upload_id, part_number)
		);`,
		`CREATE TABLE IF NOT EXISTS app_config (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("migration failed: %w", err)
		}
	}
	return nil
}
