package telegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type fakeStoredObject struct {
	msg  RemoteMessage
	data []byte
}

type fakeGroupRecord struct {
	group    ChatGroup
	messages []fakeGroupMessage
}

type fakeGroupMessage struct {
	msg       GroupMessage
	mediaData []byte
}

type FakeClient struct {
	mu              sync.RWMutex
	status          AuthStatus
	channels        map[string]Channel
	allowedChannels map[string]bool
	objects         map[string]map[string]fakeStoredObject
	groups          map[string]*fakeGroupRecord
	nextChannelID   int64
	nextMsgID       int

	FailNextUploads        int
	FailAfterCommitUploads int
	FloodWaitCount         int
	FailLogout             bool
	Require2FA             bool
	ExpectedPassword       string
	UploadCalls            int
}

func NewFakeClient() *FakeClient {
	return &FakeClient{
		status: AuthStatus{
			Stage:            "credentials",
			MaxFileSizeBytes: StandardMaxFileSize,
		},
		channels:        make(map[string]Channel),
		allowedChannels: make(map[string]bool),
		objects:         make(map[string]map[string]fakeStoredObject),
		groups:          make(map[string]*fakeGroupRecord),
		nextChannelID:   1000,
		nextMsgID:       1,
	}
}

func (f *FakeClient) Status() AuthStatus {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.status
}

func (f *FakeClient) Start(_ context.Context, apiID int, apiHash string) error {
	if apiID <= 0 || len(apiHash) != 32 {
		return errors.New("invalid api_id or api_hash")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status.Stage = "method"
	f.status.Error = ""
	return nil
}

func (f *FakeClient) StartSaved(_ context.Context) error {
	return nil
}

func (f *FakeClient) LoginPhone(_ context.Context, phone string) error {
	if !strings.HasPrefix(phone, "+") {
		return errors.New("phone must start with +")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status.Stage = "code"
	return nil
}

func (f *FakeClient) LoginCode(_ context.Context, code string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.TrimSpace(code) == "" {
		return errors.New("code required")
	}
	if f.Require2FA {
		f.status.Stage = "password"
		return nil
	}
	if f.status.ChannelID != "" {
		f.status.Stage = "ready"
	} else {
		f.status.Stage = "channel"
	}
	return nil
}

func (f *FakeClient) LoginPassword(_ context.Context, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ExpectedPassword != "" && password != f.ExpectedPassword {
		return errors.New("invalid 2FA password")
	}
	if f.status.ChannelID != "" {
		f.status.Stage = "ready"
	} else {
		f.status.Stage = "channel"
	}
	return nil
}

func (f *FakeClient) LoginQR(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status.Stage = "qr"
	f.status.QR = "data:image/png;base64,FAKEQR"
	return nil
}

func (f *FakeClient) ListChannels(_ context.Context) ([]Channel, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]Channel, 0, len(f.channels))
	for _, ch := range f.channels {
		out = append(out, ch)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (f *FakeClient) CreateChannel(_ context.Context, title string) (Channel, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Channel{}, errors.New("title required")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextChannelID++
	id := fmt.Sprintf("%d", f.nextChannelID)
	ch := Channel{ID: id, Title: title, IsPrivate: true}
	f.channels[id] = ch
	f.allowedChannels[id] = true
	if f.objects[id] == nil {
		f.objects[id] = make(map[string]fakeStoredObject)
	}
	if f.status.ChannelID == "" {
		f.status.ChannelID = id
		f.status.ChannelTitle = title
	}
	f.status.Stage = "ready"
	return ch, nil
}

func (f *FakeClient) SelectChannel(_ context.Context, channelID string) (Channel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, ok := f.channels[channelID]
	if !ok {
		return Channel{}, errors.New("channel not found")
	}
	f.allowedChannels[channelID] = true
	f.status.ChannelID = ch.ID
	f.status.ChannelTitle = ch.Title
	f.status.Stage = "ready"
	return ch, nil
}

func (f *FakeClient) RegisterAllowedChannel(channelID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowedChannels[channelID] = true
	if _, ok := f.objects[channelID]; !ok {
		f.objects[channelID] = make(map[string]fakeStoredObject)
	}
}

func (f *FakeClient) IsChannelAllowed(channelID string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.allowedChannels[channelID]
}

func (f *FakeClient) UploadObject(ctx context.Context, channelID, objectKey, caption string, src io.Reader, size int64, onProgress func(int64)) (RemoteMessage, error) {
	f.mu.Lock()
	f.UploadCalls++
	if !f.allowedChannels[channelID] {
		f.mu.Unlock()
		return RemoteMessage{}, ErrChannelNotAllowed
	}
	if f.FloodWaitCount > 0 {
		f.FloodWaitCount--
		f.mu.Unlock()
		select {
		case <-ctx.Done():
			return RemoteMessage{}, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
		f.mu.Lock()
	}
	if f.FailNextUploads > 0 {
		f.FailNextUploads--
		f.mu.Unlock()
		return RemoteMessage{}, errors.New("simulated upload interruption before commit")
	}
	if existing, ok := f.objects[channelID][objectKey]; ok {
		f.mu.Unlock()
		if onProgress != nil {
			onProgress(existing.msg.Size)
		}
		return existing.msg, nil
	}
	f.mu.Unlock()

	var buf bytes.Buffer
	reader := src
	if onProgress != nil {
		reader = &progressReader{r: src, onProgress: onProgress}
	}
	if _, err := io.Copy(&buf, reader); err != nil {
		return RemoteMessage{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.objects[channelID] == nil {
		f.objects[channelID] = make(map[string]fakeStoredObject)
	}
	f.nextMsgID++
	msg := RemoteMessage{
		MessageID: f.nextMsgID,
		ChannelID: channelID,
		ObjectKey: objectKey,
		Caption:   caption,
		Size:      int64(buf.Len()),
		Timestamp: time.Now().UTC(),
	}
	f.objects[channelID][objectKey] = fakeStoredObject{msg: msg, data: buf.Bytes()}
	if f.FailAfterCommitUploads > 0 {
		f.FailAfterCommitUploads--
		return RemoteMessage{}, errors.New("simulated network error after commit")
	}
	return msg, nil
}

func (f *FakeClient) DownloadObject(_ context.Context, channelID, objectKey string, dst io.Writer, onProgress func(int64)) error {
	f.mu.RLock()
	if !f.allowedChannels[channelID] {
		f.mu.RUnlock()
		return ErrChannelNotAllowed
	}
	obj, ok := f.objects[channelID][objectKey]
	f.mu.RUnlock()
	if !ok {
		return ErrObjectNotFound
	}
	w := dst
	if onProgress != nil {
		w = &progressWriter{w: dst, onProgress: onProgress}
	}
	_, err := io.Copy(w, bytes.NewReader(obj.data))
	return err
}

func (f *FakeClient) DeleteObjects(_ context.Context, channelID string, objectKeys []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.allowedChannels[channelID] {
		return ErrChannelNotAllowed
	}
	for _, k := range objectKeys {
		delete(f.objects[channelID], k)
	}
	return nil
}

func (f *FakeClient) ListObjects(_ context.Context, channelID, prefix string) ([]RemoteMessage, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if !f.allowedChannels[channelID] {
		return nil, ErrChannelNotAllowed
	}
	var out []RemoteMessage
	for k, obj := range f.objects[channelID] {
		if strings.HasPrefix(k, prefix) {
			out = append(out, obj.msg)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MessageID < out[j].MessageID })
	return out, nil
}

func (f *FakeClient) Disconnect(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = AuthStatus{Stage: "credentials", MaxFileSizeBytes: StandardMaxFileSize}
	if f.FailLogout {
		return ErrRevocationFailed
	}
	return nil
}

func (f *FakeClient) Close() error {
	return nil
}

func (f *FakeClient) RawObjectBytes(channelID, objectKey string) ([]byte, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	obj, ok := f.objects[channelID][objectKey]
	if !ok {
		return nil, false
	}
	cp := make([]byte, len(obj.data))
	copy(cp, obj.data)
	return cp, true
}

func (f *FakeClient) SeedGroupMessage(group ChatGroup, msg GroupMessage, mediaData []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec, ok := f.groups[group.ID]
	if !ok {
		rec = &fakeGroupRecord{group: group}
		f.groups[group.ID] = rec
	}
	cp := append([]byte(nil), mediaData...)
	rec.messages = append(rec.messages, fakeGroupMessage{msg: msg, mediaData: cp})
}

func (f *FakeClient) ListGroups(_ context.Context) ([]ChatGroup, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]ChatGroup, 0, len(f.groups))
	for _, rec := range f.groups {
		out = append(out, rec.group)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out, nil
}

func (f *FakeClient) ExportGroupMessages(_ context.Context, groupID, destDir, fileFilter string, maxMessages, maxMedia int) ([]GroupMessage, []string, error) {
	f.mu.RLock()
	rec, ok := f.groups[groupID]
	f.mu.RUnlock()
	if !ok {
		return nil, nil, errors.New("Telegram group not found in your account dialogs")
	}
	if maxMessages <= 0 {
		maxMessages = 200
	}
	if maxMedia <= 0 {
		maxMedia = 50
	}
	mediaDir := filepath.Join(destDir, "media")
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		return nil, nil, err
	}
	var (
		exported    []GroupMessage
		stagedPaths []string
		mediaCount  int
	)
	for i := len(rec.messages) - 1; i >= 0 && len(exported) < maxMessages; i-- {
		item := rec.messages[i]
		gm := item.msg
		gm.MediaFile = ""
		if mediaCount < maxMedia && len(item.mediaData) > 0 && item.msg.MediaFile != "" {
			if groupMediaMatchesFilter(item.msg.MediaFile, "", fileFilter) {
				rel := "media/" + sanitizeMediaFilename(item.msg.MediaFile)
				abs := filepath.Join(destDir, filepath.FromSlash(rel))
				if err := os.WriteFile(abs, item.mediaData, 0o400); err == nil {
					gm.MediaFile = rel
					stagedPaths = append(stagedPaths, rel)
					mediaCount++
				}
			}
		}
		exported = append(exported, gm)
	}
	if err := writeGroupTranscript(destDir, exported); err == nil {
		stagedPaths = append([]string{"messages.txt"}, stagedPaths...)
	}
	return exported, stagedPaths, nil
}
