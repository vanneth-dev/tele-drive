package backup

import (
	"database/sql"
	"encoding/json"
	"errors"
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

func (r *Repository) Create(f Folder) error {
	excl, _ := json.Marshal(f.Exclusions)
	en := 0
	if f.Enabled {
		en = 1
	}
	_, err := r.db.Exec(
		`INSERT INTO backup_folders (id, drive_id, local_path, schedule_interval_sec, exclusions_json, enabled, last_sync_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.DriveID, f.LocalPath, f.ScheduleIntervalSec, string(excl), en, f.LastSyncAt, f.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) UpdateConfig(id string, scheduleSec int, exclusions []string, enabled bool) error {
	excl, _ := json.Marshal(exclusions)
	en := 0
	if enabled {
		en = 1
	}
	res, err := r.db.Exec(
		`UPDATE backup_folders SET schedule_interval_sec = ?, exclusions_json = ?, enabled = ? WHERE id = ?`,
		scheduleSec, string(excl), en, id,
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
	row := r.db.QueryRow(
		`SELECT id, drive_id, local_path, schedule_interval_sec, exclusions_json, enabled, last_sync_at, created_at
		 FROM backup_folders WHERE id = ?`, id,
	)
	var f Folder
	var excl string
	var en int
	var created string
	if err := row.Scan(&f.ID, &f.DriveID, &f.LocalPath, &f.ScheduleIntervalSec, &excl, &en, &f.LastSyncAt, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Folder{}, ErrFolderNotFound
		}
		return Folder{}, err
	}
	_ = json.Unmarshal([]byte(excl), &f.Exclusions)
	if f.Exclusions == nil {
		f.Exclusions = []string{}
	}
	f.Enabled = en == 1
	f.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return f, nil
}

func (r *Repository) List() ([]Folder, error) {
	rows, err := r.db.Query(
		`SELECT id, drive_id, local_path, schedule_interval_sec, exclusions_json, enabled, last_sync_at, created_at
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
		if err := rows.Scan(&f.ID, &f.DriveID, &f.LocalPath, &f.ScheduleIntervalSec, &excl, &en, &f.LastSyncAt, &created); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(excl), &f.Exclusions)
		if f.Exclusions == nil {
			f.Exclusions = []string{}
		}
		f.Enabled = en == 1
		f.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, f)
	}
	return out, rows.Err()
}
