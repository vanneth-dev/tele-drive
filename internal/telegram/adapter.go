package telegram

import (
	"context"
	"errors"
	"io"
	"time"
)

const (
	StandardMaxFileSize int64 = 2 * 1000 * 1000 * 1000
	PremiumMaxFileSize  int64 = 4 * 1000 * 1000 * 1000
	DefaultChunkSize    int64 = 512 * 1024 * 1024
)

var (
	ErrChannelNotAllowed = errors.New("channel is not authorized for this drive")
	ErrNotConnected      = errors.New("telegram client is not connected")
	ErrObjectNotFound    = errors.New("remote object not found")
	ErrFloodWait         = errors.New("telegram rate limit (FLOOD_WAIT)")
	ErrRevocationFailed  = errors.New("revocation failed; terminate the session manually in Telegram -> Settings -> Devices")
)

type AuthStatus struct {
	Stage            string `json:"stage"`
	QR               string `json:"qr,omitempty"`
	Error            string `json:"error,omitempty"`
	ChannelID        string `json:"channelId,omitempty"`
	ChannelTitle     string `json:"channelTitle,omitempty"`
	IsPremium        bool   `json:"isPremium"`
	MaxFileSizeBytes int64  `json:"maxFileSizeBytes"`
}

type Channel struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	IsPrivate bool   `json:"isPrivate"`
}

type ChatGroup struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Kind     string `json:"kind"` // "group", "supergroup", or "channel"
	Username string `json:"username,omitempty"`
}

type GroupMessage struct {
	MessageID int       `json:"messageId"`
	Sender    string    `json:"sender"`
	Text      string    `json:"text"`
	Timestamp time.Time `json:"timestamp"`
	HasPhoto  bool      `json:"hasPhoto"`
	MediaFile string    `json:"mediaFile,omitempty"`
}

type RemoteMessage struct {
	MessageID int       `json:"messageId"`
	ChannelID string    `json:"channelId"`
	ObjectKey string    `json:"objectKey"`
	Caption   string    `json:"caption"`
	Size      int64     `json:"size"`
	Timestamp time.Time `json:"timestamp"`
}

type Adapter interface {
	Status() AuthStatus
	Start(ctx context.Context, apiID int, apiHash string) error
	StartSaved(ctx context.Context) error
	LoginPhone(ctx context.Context, phone string) error
	LoginCode(ctx context.Context, code string) error
	LoginPassword(ctx context.Context, password string) error
	LoginQR(ctx context.Context) error
	ListChannels(ctx context.Context) ([]Channel, error)
	CreateChannel(ctx context.Context, title string) (Channel, error)
	SelectChannel(ctx context.Context, channelID string) (Channel, error)
	RegisterAllowedChannel(channelID string)
	IsChannelAllowed(channelID string) bool
	UploadObject(ctx context.Context, channelID, objectKey, caption string, src io.Reader, size int64, onProgress func(int64)) (RemoteMessage, error)
	DownloadObject(ctx context.Context, channelID, objectKey string, dst io.Writer, onProgress func(int64)) error
	DeleteObjects(ctx context.Context, channelID string, objectKeys []string) error
	ListObjects(ctx context.Context, channelID, prefix string) ([]RemoteMessage, error)
	ListGroups(ctx context.Context) ([]ChatGroup, error)
	ExportGroupMessages(ctx context.Context, groupID, destDir, fileFilter string, maxMessages, maxMedia int) ([]GroupMessage, []string, error)
	Disconnect(ctx context.Context) error
	Close() error
}

// ChannelUpdateNotifier is optionally implemented by Telegram adapters that receive
// real-time push updates when messages are posted or deleted in an authorized channel.
type ChannelUpdateNotifier interface {
	SetChannelUpdateHandler(fn func(channelID string))
}

type progressReader struct {
	r          io.Reader
	onProgress func(int64)
	total      int64
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.total += int64(n)
		if p.onProgress != nil {
			p.onProgress(p.total)
		}
	}
	return n, err
}

type progressWriter struct {
	w          io.Writer
	onProgress func(int64)
	total      int64
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.total += int64(n)
		if p.onProgress != nil {
			p.onProgress(p.total)
		}
	}
	return n, err
}
