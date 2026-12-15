package files

import "time"

type ChunkRef struct {
	Index     int    `json:"index"`
	Hash      string `json:"hash"`
	ObjectKey string `json:"objectKey"`
	PlainSize int64  `json:"plainSize"`
	WireSize  int64  `json:"wireSize"`
	Encrypted bool   `json:"encrypted"`
	MessageID int    `json:"messageId"`
}

type FileEntry struct {
	ID               string    `json:"id"`
	DriveID          string    `json:"driveId"`
	ParentPath       string    `json:"parentPath"`
	Name             string    `json:"name"`
	FullPath         string    `json:"fullPath"`
	IsFolder         bool      `json:"isFolder"`
	Size             int64     `json:"size"`
	Hash             string    `json:"hash"`
	MimeType         string    `json:"mimeType"`
	CurrentVersionID string    `json:"currentVersionId,omitempty"`
	Trashed          bool      `json:"trashed"`
	TrashedAt        string    `json:"trashedAt,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

type FileVersion struct {
	ID                string     `json:"id"`
	FileID            string     `json:"fileId"`
	DriveID           string     `json:"driveId"`
	VersionNum        int        `json:"versionNum"`
	Size              int64      `json:"size"`
	Hash              string     `json:"hash"`
	Encrypted         bool       `json:"encrypted"`
	Chunks            []ChunkRef `json:"chunks"`
	RemoteManifestKey string     `json:"remoteManifestKey"`
	CreatedAt         time.Time  `json:"createdAt"`
}

type RemoteManifest struct {
	Schema     int        `json:"schema"`
	Event      string     `json:"event"`
	FileID     string     `json:"fileId"`
	VersionID  string     `json:"versionId,omitempty"`
	VersionNum int        `json:"versionNum,omitempty"`
	OldPath    string     `json:"oldPath,omitempty"`
	FullPath   string     `json:"fullPath"`
	MimeType   string     `json:"mimeType,omitempty"`
	Size       int64      `json:"size"`
	Hash       string     `json:"hash,omitempty"`
	Encrypted  bool       `json:"encrypted"`
	Chunks     []ChunkRef `json:"chunks,omitempty"`
	Timestamp  time.Time  `json:"timestamp"`
}
