package transfers

import "time"

type Transfer struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	DriveID    string    `json:"driveId"`
	FilePath   string    `json:"filePath"`
	Status     string    `json:"status"`
	BytesDone  int64     `json:"bytesDone"`
	BytesTotal int64     `json:"bytesTotal"`
	Error      string    `json:"error,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}
