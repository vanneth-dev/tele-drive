package files

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"localdrive/internal/database"
)

var (
	ErrFileNotFound    = errors.New("file not found")
	ErrVersionNotFound = errors.New("version not found")
	ErrAlreadyExists   = errors.New("a file or folder with that name already exists")
	ErrCaseCollision   = errors.New("a file or folder with a case-colliding name already exists")
)

type Repository struct {
	db *database.DB
}

func NewRepository(db *database.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) UpsertFile(f FileEntry) error {
	isFolder := 0
	if f.IsFolder {
		isFolder = 1
	}
	trashed := 0
	if f.Trashed {
		trashed = 1
		// Replace any older trashed entry with the same path so re-trashing a recreated
		// file or folder never violates UNIQUE(drive_id, full_path, trashed).
		_, _ = r.db.Exec(
			`DELETE FROM files WHERE drive_id = ? AND full_path = ? AND trashed = 1 AND id != ?`,
			f.DriveID, f.FullPath, f.ID,
		)
	}
	_, err := r.db.Exec(
		`INSERT INTO files (id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   parent_path = excluded.parent_path,
		   name = excluded.name,
		   full_path = excluded.full_path,
		   size = excluded.size,
		   hash = excluded.hash,
		   mime_type = excluded.mime_type,
		   current_version_id = excluded.current_version_id,
		   trashed = excluded.trashed,
		   trashed_at = excluded.trashed_at,
		   updated_at = excluded.updated_at`,
		f.ID, f.DriveID, f.ParentPath, f.Name, f.FullPath, isFolder, f.Size, f.Hash, f.MimeType,
		f.CurrentVersionID, trashed, f.TrashedAt, f.CreatedAt.UTC().Format(time.RFC3339Nano), f.UpdatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) GetByID(driveID, fileID string) (FileEntry, error) {
	return r.scanFile(r.db.QueryRow(
		`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
		 FROM files WHERE drive_id = ? AND id = ?`, driveID, fileID,
	))
}

func (r *Repository) GetByPath(driveID, fullPath string, trashed bool) (FileEntry, error) {
	t := 0
	if trashed {
		t = 1
	}
	return r.scanFile(r.db.QueryRow(
		`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
		 FROM files WHERE drive_id = ? AND full_path = ? AND trashed = ?`, driveID, fullPath, t,
	))
}

func (r *Repository) ListByParent(driveID, parentPath string, includeTrashed bool) ([]FileEntry, error) {
	var rows *sql.Rows
	var err error
	if includeTrashed {
		rows, err = r.db.Query(
			`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
			 FROM files WHERE drive_id = ? AND trashed = 1 ORDER BY is_folder DESC, name ASC`, driveID,
		)
	} else {
		rows, err = r.db.Query(
			`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
			 FROM files WHERE drive_id = ? AND parent_path = ? AND trashed = 0 ORDER BY is_folder DESC, name ASC`, driveID, parentPath,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return r.scanFiles(rows)
}

func (r *Repository) ListAllActive(driveID string) ([]FileEntry, error) {
	rows, err := r.db.Query(
		`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
		 FROM files WHERE drive_id = ? AND trashed = 0 ORDER BY full_path ASC`, driveID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return r.scanFiles(rows)
}

func (r *Repository) ListAllActiveFilesByPrefix(driveID, prefix string) ([]FileEntry, error) {
	rows, err := r.db.Query(
		`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
		 FROM files WHERE drive_id = ? AND trashed = 0 AND is_folder = 0 AND full_path LIKE ? ESCAPE '\' ORDER BY full_path ASC`,
		driveID, escapeLike(prefix)+"%",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return r.scanFiles(rows)
}

func (r *Repository) ListAllFilesByPrefixIncludingTrashed(driveID, prefix string) ([]FileEntry, error) {
	rows, err := r.db.Query(
		`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
		 FROM files WHERE drive_id = ? AND is_folder = 0 AND full_path LIKE ? ESCAPE '\' ORDER BY full_path ASC`,
		driveID, escapeLike(prefix)+"%",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return r.scanFiles(rows)
}

func (r *Repository) ListAllEntriesByPrefix(driveID, prefix string) ([]FileEntry, error) {
	rows, err := r.db.Query(
		`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
		 FROM files WHERE drive_id = ? AND full_path LIKE ? ESCAPE '\' ORDER BY is_folder ASC, full_path DESC`,
		driveID, escapeLike(prefix)+"%",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return r.scanFiles(rows)
}

func (r *Repository) Search(driveID, query string) ([]FileEntry, error) {
	like := "%" + escapeLike(strings.ToLower(query)) + "%"
	rows, err := r.db.Query(
		`SELECT id, drive_id, parent_path, name, full_path, is_folder, size, hash, mime_type, current_version_id, trashed, trashed_at, created_at, updated_at
		 FROM files WHERE drive_id = ? AND trashed = 0 AND LOWER(full_path) LIKE ? ESCAPE '\' ORDER BY is_folder DESC, full_path ASC LIMIT 200`,
		driveID, like,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return r.scanFiles(rows)
}

func (r *Repository) SiblingNames(driveID, parentPath string) ([]string, error) {
	return r.SiblingNamesExcluding(driveID, parentPath, "")
}

func (r *Repository) SiblingNamesExcluding(driveID, parentPath, excludeID string) ([]string, error) {
	rows, err := r.db.Query(
		`SELECT name FROM files WHERE drive_id = ? AND parent_path = ? AND trashed = 0 AND id != ?`,
		driveID, parentPath, excludeID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (r *Repository) InsertVersion(v FileVersion) error {
	chunksJSON, err := json.Marshal(v.Chunks)
	if err != nil {
		return err
	}
	enc := 0
	if v.Encrypted {
		enc = 1
	}
	_, err = r.db.Exec(
		`INSERT INTO file_versions (id, file_id, drive_id, version_num, size, hash, encrypted, chunks_json, remote_manifest_key, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(remote_manifest_key) DO NOTHING`,
		v.ID, v.FileID, v.DriveID, v.VersionNum, v.Size, v.Hash, enc, string(chunksJSON), v.RemoteManifestKey, v.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) ListVersions(driveID, fileID string) ([]FileVersion, error) {
	rows, err := r.db.Query(
		`SELECT id, file_id, drive_id, version_num, size, hash, encrypted, chunks_json, remote_manifest_key, created_at
		 FROM file_versions WHERE drive_id = ? AND file_id = ? ORDER BY version_num DESC`, driveID, fileID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileVersion
	for rows.Next() {
		v, err := scanVersionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *Repository) GetVersion(driveID, versionID string) (FileVersion, error) {
	row := r.db.QueryRow(
		`SELECT id, file_id, drive_id, version_num, size, hash, encrypted, chunks_json, remote_manifest_key, created_at
		 FROM file_versions WHERE drive_id = ? AND id = ?`, driveID, versionID,
	)
	var v FileVersion
	var enc int
	var chunksStr, created string
	if err := row.Scan(&v.ID, &v.FileID, &v.DriveID, &v.VersionNum, &v.Size, &v.Hash, &enc, &chunksStr, &v.RemoteManifestKey, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return FileVersion{}, ErrVersionNotFound
		}
		return FileVersion{}, err
	}
	v.Encrypted = enc == 1
	_ = json.Unmarshal([]byte(chunksStr), &v.Chunks)
	v.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return v, nil
}

func (r *Repository) NextVersionNum(driveID, fileID string) (int, error) {
	var maxNum sql.NullInt64
	err := r.db.QueryRow(`SELECT MAX(version_num) FROM file_versions WHERE drive_id = ? AND file_id = ?`, driveID, fileID).Scan(&maxNum)
	if err != nil {
		return 0, err
	}
	if !maxNum.Valid {
		return 1, nil
	}
	return int(maxNum.Int64) + 1, nil
}

func (r *Repository) FindChunk(driveID, hash string, encrypted bool) (ChunkRef, bool, error) {
	enc := 0
	if encrypted {
		enc = 1
	}
	var c ChunkRef
	err := r.db.QueryRow(
		`SELECT object_key, size, message_id FROM chunks WHERE drive_id = ? AND hash = ? AND encrypted = ?`,
		driveID, hash, enc,
	).Scan(&c.ObjectKey, &c.WireSize, &c.MessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return ChunkRef{}, false, nil
	}
	if err != nil {
		return ChunkRef{}, false, err
	}
	c.Hash = hash
	c.Encrypted = encrypted
	return c, true, nil
}

func (r *Repository) SaveChunk(driveID string, c ChunkRef) error {
	enc := 0
	if c.Encrypted {
		enc = 1
	}
	_, err := r.db.Exec(
		`INSERT INTO chunks (drive_id, hash, encrypted, object_key, size, message_id, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(drive_id, hash, encrypted) DO NOTHING`,
		driveID, c.Hash, enc, c.ObjectKey, c.WireSize, c.MessageID, time.Now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) DeleteDriveFiles(driveID string) error {
	if _, err := r.db.Exec(`DELETE FROM file_versions WHERE drive_id = ?`, driveID); err != nil {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM files WHERE drive_id = ?`, driveID); err != nil {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM chunks WHERE drive_id = ?`, driveID); err != nil {
		return err
	}
	return nil
}

func (r *Repository) ReferencedChunkKeys(driveID, excludeFileID string) (map[string]bool, error) {
	rows, err := r.db.Query(
		`SELECT chunks_json FROM file_versions WHERE drive_id = ? AND file_id != ?`, driveID, excludeFileID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	used := make(map[string]bool)
	for rows.Next() {
		var chunksStr string
		if err := rows.Scan(&chunksStr); err != nil {
			return nil, err
		}
		var refs []ChunkRef
		if err := json.Unmarshal([]byte(chunksStr), &refs); err == nil {
			for _, ref := range refs {
				used[ref.ObjectKey] = true
			}
		}
	}
	return used, rows.Err()
}

func (r *Repository) HardDeleteFile(driveID, fileID string, orphanChunkKeys []string) error {
	if _, err := r.db.Exec(`DELETE FROM file_versions WHERE drive_id = ? AND file_id = ?`, driveID, fileID); err != nil {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM files WHERE drive_id = ? AND id = ?`, driveID, fileID); err != nil {
		return err
	}
	for _, key := range orphanChunkKeys {
		_, _ = r.db.Exec(`DELETE FROM chunks WHERE drive_id = ? AND object_key = ?`, driveID, key)
	}
	return nil
}

func (r *Repository) scanFile(row *sql.Row) (FileEntry, error) {
	var f FileEntry
	var isFolder, trashed int
	var created, updated string
	if err := row.Scan(&f.ID, &f.DriveID, &f.ParentPath, &f.Name, &f.FullPath, &isFolder, &f.Size, &f.Hash, &f.MimeType, &f.CurrentVersionID, &trashed, &f.TrashedAt, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return FileEntry{}, ErrFileNotFound
		}
		return FileEntry{}, err
	}
	f.IsFolder = isFolder == 1
	f.Trashed = trashed == 1
	f.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	f.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return f, nil
}

func (r *Repository) scanFiles(rows *sql.Rows) ([]FileEntry, error) {
	var out []FileEntry
	for rows.Next() {
		var f FileEntry
		var isFolder, trashed int
		var created, updated string
		if err := rows.Scan(&f.ID, &f.DriveID, &f.ParentPath, &f.Name, &f.FullPath, &isFolder, &f.Size, &f.Hash, &f.MimeType, &f.CurrentVersionID, &trashed, &f.TrashedAt, &created, &updated); err != nil {
			return nil, err
		}
		f.IsFolder = isFolder == 1
		f.Trashed = trashed == 1
		f.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		f.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		out = append(out, f)
	}
	return out, rows.Err()
}

func scanVersionRow(rows *sql.Rows) (FileVersion, error) {
	var v FileVersion
	var enc int
	var chunksStr, created string
	if err := rows.Scan(&v.ID, &v.FileID, &v.DriveID, &v.VersionNum, &v.Size, &v.Hash, &enc, &chunksStr, &v.RemoteManifestKey, &created); err != nil {
		return FileVersion{}, err
	}
	v.Encrypted = enc == 1
	_ = json.Unmarshal([]byte(chunksStr), &v.Chunks)
	v.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return v, nil
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}
