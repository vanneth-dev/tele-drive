package agents

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"localdrive/internal/database"
)

var ErrGroupNotFound = errors.New("agent access group not found")

type Repository struct {
	db *database.DB
}

func NewRepository(db *database.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) CreateGroup(g AccessGroup) error {
	prefixesJSON, _ := json.Marshal(g.Prefixes)
	if g.SourceType == "" {
		g.SourceType = SourceDrive
	}
	_, err := r.db.Exec(
		`INSERT INTO agent_access_groups (id, drive_id, name, source_type, telegram_group_id, telegram_group_title, prefixes_json, file_filter, max_files, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.ID, g.DriveID, g.Name, g.SourceType, g.TelegramGroupID, g.TelegramGroupTitle, string(prefixesJSON), g.FileFilter, g.MaxFiles, g.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) UpdateGroup(g AccessGroup) error {
	prefixesJSON, _ := json.Marshal(g.Prefixes)
	if g.SourceType == "" {
		g.SourceType = SourceDrive
	}
	res, err := r.db.Exec(
		`UPDATE agent_access_groups SET name = ?, source_type = ?, telegram_group_id = ?, telegram_group_title = ?, prefixes_json = ?, file_filter = ?, max_files = ? WHERE id = ?`,
		g.Name, g.SourceType, g.TelegramGroupID, g.TelegramGroupTitle, string(prefixesJSON), g.FileFilter, g.MaxFiles, g.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrGroupNotFound
	}
	return nil
}

func (r *Repository) DeleteGroup(id string) error {
	_, err := r.db.Exec(`DELETE FROM agent_access_groups WHERE id = ?`, id)
	return err
}

func (r *Repository) GetGroupByID(id string) (AccessGroup, error) {
	row := r.db.QueryRow(
		`SELECT id, drive_id, name, source_type, telegram_group_id, telegram_group_title, prefixes_json, file_filter, max_files, created_at
		 FROM agent_access_groups WHERE id = ?`, id,
	)
	var g AccessGroup
	var prefixesJSON, created string
	if err := row.Scan(&g.ID, &g.DriveID, &g.Name, &g.SourceType, &g.TelegramGroupID, &g.TelegramGroupTitle, &prefixesJSON, &g.FileFilter, &g.MaxFiles, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AccessGroup{}, ErrGroupNotFound
		}
		return AccessGroup{}, err
	}
	if g.SourceType == "" {
		g.SourceType = SourceDrive
	}
	_ = json.Unmarshal([]byte(prefixesJSON), &g.Prefixes)
	if g.Prefixes == nil {
		g.Prefixes = []string{}
	}
	g.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return g, nil
}

func (r *Repository) ListGroups(driveID string) ([]AccessGroup, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if driveID != "" {
		rows, err = r.db.Query(
			`SELECT id, drive_id, name, source_type, telegram_group_id, telegram_group_title, prefixes_json, file_filter, max_files, created_at
			 FROM agent_access_groups WHERE drive_id = ? ORDER BY created_at ASC`, driveID,
		)
	} else {
		rows, err = r.db.Query(
			`SELECT id, drive_id, name, source_type, telegram_group_id, telegram_group_title, prefixes_json, file_filter, max_files, created_at
			 FROM agent_access_groups ORDER BY created_at ASC`,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AccessGroup
	for rows.Next() {
		var g AccessGroup
		var prefixesJSON, created string
		if err := rows.Scan(&g.ID, &g.DriveID, &g.Name, &g.SourceType, &g.TelegramGroupID, &g.TelegramGroupTitle, &prefixesJSON, &g.FileFilter, &g.MaxFiles, &created); err != nil {
			return nil, err
		}
		if g.SourceType == "" {
			g.SourceType = SourceDrive
		}
		_ = json.Unmarshal([]byte(prefixesJSON), &g.Prefixes)
		if g.Prefixes == nil {
			g.Prefixes = []string{}
		}
		g.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r *Repository) AppendMessage(m ChatMessage) error {
	stagedJSON, _ := json.Marshal(m.StagedFiles)
	_, err := r.db.Exec(
		`INSERT INTO agent_chat_messages (id, group_id, agent_cli, role, content, staged_files_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.GroupID, m.AgentCLI, m.Role, m.Content, string(stagedJSON), m.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (r *Repository) ListMessages(groupID string, limit int) ([]ChatMessage, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := r.db.Query(
		`SELECT id, group_id, agent_cli, role, content, staged_files_json, created_at
		 FROM agent_chat_messages WHERE group_id = ? ORDER BY created_at ASC LIMIT ?`,
		groupID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ChatMessage
	for rows.Next() {
		var m ChatMessage
		var stagedJSON, created string
		if err := rows.Scan(&m.ID, &m.GroupID, &m.AgentCLI, &m.Role, &m.Content, &stagedJSON, &created); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(stagedJSON), &m.StagedFiles)
		m.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Repository) ClearMessages(groupID string) error {
	_, err := r.db.Exec(`DELETE FROM agent_chat_messages WHERE group_id = ?`, groupID)
	return err
}
