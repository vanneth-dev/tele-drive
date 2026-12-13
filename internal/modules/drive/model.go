package drive

import "time"

const RecoveryObjectKey = "meta.recovery.age"

type Drive struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	ChannelID   string    `json:"channelId"`
	Encrypted   bool      `json:"encrypted"`
	Unlocked    bool      `json:"unlocked"`
	MaxFileSize int64     `json:"maxFileSize"`
	ChunkSize   int64     `json:"chunkSize"`
	CreatedAt   time.Time `json:"createdAt"`
}
