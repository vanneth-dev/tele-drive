package drive

import (
	"database/sql"
	"errors"
	"time"

	"localdrive/internal/database"
)

var ErrDriveNotFound = errors.New("drive not found")

type Repository struct {
	db *database.DB
}

func NewRepository(db *database.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(d Drive) error {
	enc := 0
	if d.Encrypted {
		enc = 1
	}
	_, err := r.db.Exec(
		`INSERT INTO drives (id, name, channel_id, encrypted, max_file_size, chunk_size, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.Name, d.ChannelID, enc, d.MaxFileSize, d.ChunkSize, d.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) UpdateEncrypted(id string, encrypted bool) error {
	enc := 0
	if encrypted {
		enc = 1
	}
	_, err := r.db.Exec(`UPDATE drives SET encrypted = ? WHERE id = ?`, enc, id)
	return err
}

func (r *Repository) GetByID(id string) (Drive, error) {
	return r.scanOne(r.db.QueryRow(
		`SELECT id, name, channel_id, encrypted, max_file_size, chunk_size, created_at FROM drives WHERE id = ?`, id,
	))
}

func (r *Repository) GetByName(name string) (Drive, error) {
	return r.scanOne(r.db.QueryRow(
		`SELECT id, name, channel_id, encrypted, max_file_size, chunk_size, created_at FROM drives WHERE name = ?`, name,
	))
}

func (r *Repository) GetByChannelID(channelID string) (Drive, error) {
	return r.scanOne(r.db.QueryRow(
		`SELECT id, name, channel_id, encrypted, max_file_size, chunk_size, created_at FROM drives WHERE channel_id = ?`, channelID,
	))
}

func (r *Repository) List() ([]Drive, error) {
	rows, err := r.db.Query(
		`SELECT id, name, channel_id, encrypted, max_file_size, chunk_size, created_at FROM drives ORDER BY created_at ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Drive
	for rows.Next() {
		var d Drive
		var enc int
		var created string
		if err := rows.Scan(&d.ID, &d.Name, &d.ChannelID, &enc, &d.MaxFileSize, &d.ChunkSize, &created); err != nil {
			return nil, err
		}
		d.Encrypted = enc == 1
		d.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *Repository) DeleteAll() error {
	_, err := r.db.Exec(`DELETE FROM drives`)
	return err
}

func (r *Repository) GetConfig(key string) (string, error) {
	var val string
	err := r.db.QueryRow(`SELECT value FROM app_config WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

func (r *Repository) SetConfig(key, value string) error {
	_, err := r.db.Exec(
		`INSERT INTO app_config (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	return err
}

func (r *Repository) scanOne(row *sql.Row) (Drive, error) {
	var d Drive
	var enc int
	var created string
	if err := row.Scan(&d.ID, &d.Name, &d.ChannelID, &enc, &d.MaxFileSize, &d.ChunkSize, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Drive{}, ErrDriveNotFound
		}
		return Drive{}, err
	}
	d.Encrypted = enc == 1
	d.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return d, nil
}
