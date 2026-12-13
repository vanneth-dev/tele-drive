package backup

import "time"

type Folder struct {
	ID                  string    `json:"id"`
	DriveID             string    `json:"driveId"`
	LocalPath           string    `json:"localPath"`
	ScheduleIntervalSec int       `json:"scheduleIntervalSec"`
	Exclusions          []string  `json:"exclusions"`
	Enabled             bool      `json:"enabled"`
	LastSyncAt          string    `json:"lastSyncAt,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
}

type SyncResult struct {
	FolderID string `json:"folderId"`
	Uploaded int    `json:"uploaded"`
	Skipped  int    `json:"skipped"`
	Errors   int    `json:"errors"`
}
