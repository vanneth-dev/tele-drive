package backup

import "time"

const (
	SyncModeBidirectional = "bidirectional"
	SyncModeBackup        = "backup"
)

type Folder struct {
	ID                  string    `json:"id"`
	DriveID             string    `json:"driveId"`
	LocalPath           string    `json:"localPath"`
	RemotePrefix        string    `json:"remotePrefix"`
	SyncMode            string    `json:"syncMode"`
	ScheduleIntervalSec int       `json:"scheduleIntervalSec"`
	Exclusions          []string  `json:"exclusions"`
	Enabled             bool      `json:"enabled"`
	LastSyncAt          string    `json:"lastSyncAt,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
}

type SyncStateEntry struct {
	FolderID      string
	RelPath       string
	LastHash      string
	LastVersionID string
	UpdatedAt     time.Time
}

type SyncResult struct {
	FolderID   string `json:"folderId"`
	Uploaded   int    `json:"uploaded"`
	Downloaded int    `json:"downloaded"`
	Deleted    int    `json:"deleted"`
	Conflicts  int    `json:"conflicts"`
	Skipped    int    `json:"skipped"`
	Errors     int    `json:"errors"`
}
