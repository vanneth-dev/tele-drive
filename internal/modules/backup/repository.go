package backup

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"localdrive/internal/database"
)

var ErrFolderNotFound = errors.New("approved backup folder not found")

type Repository struct {
	db *database.DB
}

func NewRepository(db *database.DB) *Repository {
	return &Repository{db: db}
}

func normalizeSyncMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case SyncModeBackup, "one-way", "upload-only":
		return SyncModeBackup
	default:
		return SyncModeBidirectional
	}
}

func normalizeRemotePrefix(prefix, localPath string) string {
	p := strings.Trim(strings.TrimSpace(prefix), "/")
	if p == "" {
		return "backups/" + filepath.Base(localPath)
	}
	return p
}

func (r *Repository) Create(f Folder) error {
	excl, _ := json.Marshal(f.Exclusions)
	en := 0
	if f.Enabled {
		en = 1
	}
	f.RemotePrefix = normalizeRemotePrefix(f.RemotePrefix, f.LocalPath)
	f.SyncMode = normalizeSyncMode(f.SyncMode)
	_, err := r.db.Exec(
		`INSERT INTO backup_folders (id, drive_id, local_path, remote_prefix, sync_mode, schedule_interval_sec, exclusions_json, enabled, last_sync_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.DriveID, f.LocalPath, f.RemotePrefix, f.SyncMode, f.ScheduleIntervalSec, string(excl), en, f.LastSyncAt, f.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) UpdateConfig(id string, scheduleSec int, exclusions []string, enabled bool, syncMode, remotePrefix string) error {
	existing, err := r.GetByID(id)
	if err != nil {
		return err
	}
	excl, _ := json.Marshal(exclusions)
	en := 0
	if enabled {
		en = 1
	}
	if strings.TrimSpace(syncMode) == "" {
		syncMode = existing.SyncMode
	}
	syncMode = normalizeSyncMode(syncMode)
	if strings.TrimSpace(remotePrefix) == "" {
		remotePrefix = existing.RemotePrefix
	}
	remotePrefix = normalizeRemotePrefix(remotePrefix, existing.LocalPath)

	res, err := r.db.Exec(
		`UPDATE backup_folders SET schedule_interval_sec = ?, exclusions_json = ?, enabled = ?, sync_mode = ?, remote_prefix = ? WHERE id = ?`,
		scheduleSec, string(excl), en, syncMode, remotePrefix, id,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrFolderNotFound
	}
	return nil
}

func (r *Repository) UpdateLastSync(id string, ts time.Time) error {
	_, err := r.db.Exec(`UPDATE backup_folders SET last_sync_at = ? WHERE id = ?`, ts.UTC().Format(time.RFC3339Nano), id)
	return err
}

func (r *Repository) Delete(id string) error {
	_, err := r.db.Exec(`DELETE FROM backup_folders WHERE id = ?`, id)
	return err
}

func (r *Repository) GetByID(id string) (Folder, error) {
	return r.getByQuery(`SELECT id, drive_id, local_path, remote_prefix, sync_mode, schedule_interval_sec, exclusions_json, enabled, last_sync_at, created_at FROM backup_folders WHERE id = ?`, id)
}

func (r *Repository) GetByLocalPath(localPath string) (Folder, error) {
	return r.getByQuery(`SELECT id, drive_id, local_path, remote_prefix, sync_mode, schedule_interval_sec, exclusions_json, enabled, last_sync_at, created_at FROM backup_folders WHERE local_path = ?`, localPath)
}

func (r *Repository) getByQuery(query, arg string) (Folder, error) {
	row := r.db.QueryRow(query, arg)
	var f Folder
	var excl string
	var en int
	var created string
	if err := row.Scan(&f.ID, &f.DriveID, &f.LocalPath, &f.RemotePrefix, &f.SyncMode, &f.ScheduleIntervalSec, &excl, &en, &f.LastSyncAt, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Folder{}, ErrFolderNotFound
		}
		return Folder{}, err
	}
	_ = json.Unmarshal([]byte(excl), &f.Exclusions)
	if f.Exclusions == nil {
		f.Exclusions = []string{}
	}
	f.RemotePrefix = normalizeRemotePrefix(f.RemotePrefix, f.LocalPath)
	f.SyncMode = normalizeSyncMode(f.SyncMode)
	f.Enabled = en == 1
	f.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return f, nil
}

func (r *Repository) List() ([]Folder, error) {
	rows, err := r.db.Query(
		`SELECT id, drive_id, local_path, remote_prefix, sync_mode, schedule_interval_sec, exclusions_json, enabled, last_sync_at, created_at
		 FROM backup_folders ORDER BY created_at ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		var f Folder
		var excl string
		var en int
		var created string
		if err := rows.Scan(&f.ID, &f.DriveID, &f.LocalPath, &f.RemotePrefix, &f.SyncMode, &f.ScheduleIntervalSec, &excl, &en, &f.LastSyncAt, &created); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(excl), &f.Exclusions)
		if f.Exclusions == nil {
			f.Exclusions = []string{}
		}
		f.RemotePrefix = normalizeRemotePrefix(f.RemotePrefix, f.LocalPath)
		f.SyncMode = normalizeSyncMode(f.SyncMode)
		f.Enabled = en == 1
		f.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (r *Repository) ListSyncState(folderID string) (map[string]SyncStateEntry, error) {
	rows, err := r.db.Query(
		`SELECT folder_id, rel_path, last_hash, last_version_id, updated_at
		 FROM backup_sync_state WHERE folder_id = ?`, folderID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]SyncStateEntry)
	for rows.Next() {
		var e SyncStateEntry
		var updated string
		if err := rows.Scan(&e.FolderID, &e.RelPath, &e.LastHash, &e.LastVersionID, &updated); err != nil {
			return nil, err
		}
		e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		out[e.RelPath] = e
	}
	return out, rows.Err()
}

func (r *Repository) UpsertSyncState(e SyncStateEntry) error {
	ts := e.UpdatedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	_, err := r.db.Exec(
		`INSERT INTO backup_sync_state (folder_id, rel_path, last_hash, last_version_id, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(folder_id, rel_path) DO UPDATE SET
		   last_hash = excluded.last_hash,
		   last_version_id = excluded.last_version_id,
		   updated_at = excluded.updated_at`,
		e.FolderID, e.RelPath, e.LastHash, e.LastVersionID, ts.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) DeleteSyncState(folderID, relPath string) error {
	_, err := r.db.Exec(
		`DELETE FROM backup_sync_state WHERE folder_id = ? AND rel_path = ?`,
		folderID, relPath,
	)
	return err
}
