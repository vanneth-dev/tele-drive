package s3

import (
	"database/sql"
	"errors"
	"time"

	"localdrive/internal/database"
)

var (
	ErrKeyNotFound    = errors.New("S3 access key not found")
	ErrUploadNotFound = errors.New("multipart upload not found")
)

type Repository struct {
	db *database.DB
}

func NewRepository(db *database.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) CreateKey(k AccessKey) error {
	_, err := r.db.Exec(
		`INSERT INTO s3_keys (access_key_id, label, created_at, revoked_at) VALUES (?, ?, ?, ?)`,
		k.AccessKeyID, k.Label, k.CreatedAt, k.RevokedAt,
	)
	return err
}

func (r *Repository) GetActiveKey(accessKeyID string) (AccessKey, error) {
	var k AccessKey
	err := r.db.QueryRow(
		`SELECT access_key_id, label, created_at, revoked_at FROM s3_keys WHERE access_key_id = ? AND revoked_at = ''`,
		accessKeyID,
	).Scan(&k.AccessKeyID, &k.Label, &k.CreatedAt, &k.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AccessKey{}, ErrKeyNotFound
	}
	return k, err
}

func (r *Repository) ListKeys() ([]AccessKey, error) {
	rows, err := r.db.Query(
		`SELECT access_key_id, label, created_at, revoked_at FROM s3_keys ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccessKey
	for rows.Next() {
		var k AccessKey
		if err := rows.Scan(&k.AccessKeyID, &k.Label, &k.CreatedAt, &k.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (r *Repository) RevokeKey(accessKeyID string) error {
	res, err := r.db.Exec(
		`UPDATE s3_keys SET revoked_at = ? WHERE access_key_id = ? AND revoked_at = ''`,
		time.Now().UTC().Format(time.RFC3339Nano), accessKeyID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrKeyNotFound
	}
	return nil
}

func (r *Repository) CreateMultipart(u MultipartUpload) error {
	_, err := r.db.Exec(
		`INSERT INTO s3_multipart_uploads (upload_id, bucket, object_key, content_type, created_at) VALUES (?, ?, ?, ?, ?)`,
		u.UploadID, u.Bucket, u.ObjectKey, u.ContentType, u.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) GetMultipart(uploadID string) (MultipartUpload, error) {
	var u MultipartUpload
	var created string
	err := r.db.QueryRow(
		`SELECT upload_id, bucket, object_key, content_type, created_at FROM s3_multipart_uploads WHERE upload_id = ?`,
		uploadID,
	).Scan(&u.UploadID, &u.Bucket, &u.ObjectKey, &u.ContentType, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return MultipartUpload{}, ErrUploadNotFound
	}
	if err != nil {
		return MultipartUpload{}, err
	}
	u.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return u, nil
}

func (r *Repository) DeleteMultipart(uploadID string) error {
	_, err := r.db.Exec(`DELETE FROM s3_multipart_uploads WHERE upload_id = ?`, uploadID)
	return err
}

func (r *Repository) UpsertPart(p MultipartPart) error {
	_, err := r.db.Exec(
		`INSERT INTO s3_multipart_parts (upload_id, part_number, etag, size, temp_path, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(upload_id, part_number) DO UPDATE SET
		   etag = excluded.etag,
		   size = excluded.size,
		   temp_path = excluded.temp_path,
		   created_at = excluded.created_at`,
		p.UploadID, p.PartNumber, p.ETag, p.Size, p.TempPath, p.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) ListParts(uploadID string) ([]MultipartPart, error) {
	rows, err := r.db.Query(
		`SELECT upload_id, part_number, etag, size, temp_path, created_at
		 FROM s3_multipart_parts WHERE upload_id = ? ORDER BY part_number ASC`, uploadID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MultipartPart
	for rows.Next() {
		var p MultipartPart
		var created string
		if err := rows.Scan(&p.UploadID, &p.PartNumber, &p.ETag, &p.Size, &p.TempPath, &created); err != nil {
			return nil, err
		}
		p.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, p)
	}
	return out, rows.Err()
}
