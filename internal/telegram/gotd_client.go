package telegram

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/session"
	gotd "github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"rsc.io/qr"

	"localdrive/internal/crypto"
)

const (
	filenamePrefix = "teledrive-v1."
	emptyMimeType  = "application/x-teledrive-empty"
	sessionFile    = "session.enc"
	connFile       = "connection.enc"
)

var (
	apiHashPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
	phonePattern   = regexp.MustCompile(`^\+[1-9][0-9]{4,14}$`)
	objectKeyRegex = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,200}$`)
)

type savedPeer struct {
	ChannelID  int64  `json:"channelId"`
	AccessHash int64  `json:"accessHash"`
	Title      string `json:"title"`
}

type connectionConfig struct {
	APIID           int                  `json:"apiId"`
	APIHash         string               `json:"apiHash"`
	PrimaryChannel  string               `json:"primaryChannel,omitempty"`
	AllowedChannels map[string]savedPeer `json:"allowedChannels,omitempty"`
}

type encryptedSessionStorage struct {
	dir string
	key []byte
	mu  sync.Mutex
}

func (s *encryptedSessionStorage) LoadSession(_ context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(s.dir, sessionFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, session.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return crypto.DecryptWithKey(s.key, raw)
}

func (s *encryptedSessionStorage) StoreSession(_ context.Context, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	enc, err := crypto.EncryptWithKey(s.key, data)
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, sessionFile+".tmp")
	if err := os.WriteFile(tmp, enc, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, sessionFile))
}

type GotdClient struct {
	dataDir   string
	cryptoSvc *crypto.Service

	lifecycle sync.Mutex
	actions   sync.Mutex
	mu        sync.RWMutex
	status    AuthStatus
	cfg       connectionConfig
	masterKey []byte
	client    *gotd.Client
	qrToken   qrlogin.LoggedIn
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}

	onChannelUpdate func(channelID string)
	phone     string
	codeHash  string

	indexMu sync.Mutex
	indexes map[string]map[string]int
}

func NewGotdClient(dataDir string, cryptoSvc *crypto.Service) *GotdClient {
	return &GotdClient{
		dataDir:   dataDir,
		cryptoSvc: cryptoSvc,
		status: AuthStatus{
			Stage:            "credentials",
			MaxFileSizeBytes: StandardMaxFileSize,
		},
		indexes: make(map[string]map[string]int),
	}
}

func (c *GotdClient) Status() AuthStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

func (c *GotdClient) setStage(stage, errMsg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.Stage = stage
	c.status.Error = errMsg
	if stage != "qr" {
		c.status.QR = ""
	}
}

func (c *GotdClient) saveConfigLocked() error {
	if c.masterKey == nil {
		return errors.New("master key unavailable")
	}
	raw, err := json.Marshal(c.cfg)
	if err != nil {
		return err
	}
	enc, err := crypto.EncryptWithKey(c.masterKey, raw)
	if err != nil {
		return err
	}
	tmp := filepath.Join(c.dataDir, connFile+".tmp")
	if err := os.WriteFile(tmp, enc, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(c.dataDir, connFile))
}

func (c *GotdClient) loadConfig(key []byte) (connectionConfig, error) {
	var cfg connectionConfig
	raw, err := os.ReadFile(filepath.Join(c.dataDir, connFile))
	if err != nil {
		return cfg, err
	}
	plain, err := crypto.DecryptWithKey(key, raw)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(plain, &cfg); err != nil {
		return cfg, err
	}
	if cfg.AllowedChannels == nil {
		cfg.AllowedChannels = make(map[string]savedPeer)
	}
	return cfg, nil
}

func floodWaitMiddleware(next tg.Invoker) gotd.InvokeFunc {
	return func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
		for {
			err := next.Invoke(ctx, input, output)
			wait, ok := tgerr.AsFloodWait(err)
			if !ok {
				return err
			}
			timer := time.NewTimer(wait + time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
}

func (c *GotdClient) StartSaved(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(c.dataDir, connFile)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return c.startInternal(ctx, 0, "", false)
}

func (c *GotdClient) Start(ctx context.Context, apiID int, apiHash string) error {
	if apiID <= 0 || apiID > 2147483647 || !apiHashPattern.MatchString(apiHash) {
		return errors.New("enter a valid numeric API ID and 32-character hexadecimal API hash")
	}
	return c.startInternal(ctx, apiID, apiHash, true)
}

func (c *GotdClient) startInternal(parent context.Context, apiID int, apiHash string, fresh bool) error {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()

	if c.done != nil {
		select {
		case <-c.done:
			c.done = nil
		default:
			return errors.New("telegram connection is already active")
		}
	}

	var key []byte
	var err error
	if fresh {
		key, err = c.cryptoSvc.GetOrCreateMasterKey()
	} else {
		key, err = c.cryptoSvc.GetMasterKey()
	}
	if err != nil {
		c.setStage("credentials", err.Error())
		return err
	}

	cfg, err := c.loadConfig(key)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && fresh {
			cfg = connectionConfig{AllowedChannels: make(map[string]savedPeer)}
		} else {
			c.setStage("credentials", err.Error())
			return err
		}
	}

	if fresh {
		if cfg.APIID != 0 && (cfg.APIID != apiID || cfg.APIHash != apiHash) {
			return errors.New("disconnect the existing session before changing API credentials")
		}
		cfg.APIID = apiID
		cfg.APIHash = apiHash
		c.masterKey = key
		c.cfg = cfg
		if err := c.saveConfigLocked(); err != nil {
			return err
		}
	}

	storage := &encryptedSessionStorage{dir: c.dataDir, key: key}
	dispatch := tg.NewUpdateDispatcher()
	dispatch.OnNewChannelMessage(func(_ context.Context, _ tg.Entities, u *tg.UpdateNewChannelMessage) error {
		if msg, ok := u.Message.(*tg.Message); ok {
			if peer, ok := msg.PeerID.(*tg.PeerChannel); ok {
				c.notifyChannelUpdate(strconv.FormatInt(peer.ChannelID, 10))
			}
		}
		return nil
	})
	dispatch.OnDeleteChannelMessages(func(_ context.Context, _ tg.Entities, u *tg.UpdateDeleteChannelMessages) error {
		c.notifyChannelUpdate(strconv.FormatInt(u.ChannelID, 10))
		return nil
	})
	qr := qrlogin.OnLoginToken(dispatch)
	td := gotd.NewClient(cfg.APIID, cfg.APIHash, gotd.Options{
		SessionStorage: storage,
		UpdateHandler:  dispatch,
		Middlewares:    []gotd.Middleware{gotd.MiddlewareFunc(floodWaitMiddleware)},
	})

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	c.done = done
	c.cancel = cancel
	c.mu.Lock()
	c.masterKey = key
	c.cfg = cfg
	c.client = td
	c.qrToken = qr
	c.ctx = runCtx
	c.status = AuthStatus{
		Stage:            "connecting",
		ChannelID:        cfg.PrimaryChannel,
		MaxFileSizeBytes: StandardMaxFileSize,
	}
	if p, ok := cfg.AllowedChannels[cfg.PrimaryChannel]; ok {
		c.status.ChannelTitle = p.Title
	}
	c.mu.Unlock()

	go func() {
		defer close(done)
		err := td.Run(runCtx, func(ctx context.Context) error {
			st, err := td.Auth().Status(ctx)
			if err != nil {
				return err
			}
			if !st.Authorized {
				c.setStage("method", "")
			} else {
				c.refreshPremiumStatus(ctx, td)
				if cfg.PrimaryChannel == "" {
					c.setStage("channel", "")
				} else {
					c.setStage("ready", "")
				}
			}
			<-ctx.Done()
			return ctx.Err()
		})
		if err != nil && runCtx.Err() == nil {
			c.setStage("credentials", fmt.Sprintf("Telegram connection failed: %v", err))
		}
	}()

	return nil
}

func (c *GotdClient) refreshPremiumStatus(ctx context.Context, td *gotd.Client) {
	self, err := td.Self(ctx)
	if err != nil || self == nil {
		return
	}
	c.mu.Lock()
	c.status.IsPremium = self.Premium
	if self.Premium {
		c.status.MaxFileSizeBytes = PremiumMaxFileSize
	} else {
		c.status.MaxFileSizeBytes = StandardMaxFileSize
	}
	c.mu.Unlock()
}

func (c *GotdClient) LoginPhone(ctx context.Context, phone string) error {
	c.actions.Lock()
	defer c.actions.Unlock()
	if !phonePattern.MatchString(phone) {
		return errors.New("enter a phone number in international format beginning with +")
	}
	c.mu.RLock()
	td, stage := c.client, c.status.Stage
	c.mu.RUnlock()
	if td == nil || stage != "method" {
		return errors.New("phone sign-in is not available in the current stage")
	}
	sent, err := td.Auth().SendCode(ctx, phone, auth.SendCodeOptions{})
	if err != nil {
		return errors.New("Telegram rejected the phone sign-in request")
	}
	switch code := sent.(type) {
	case *tg.AuthSentCode:
		c.phone = phone
		c.codeHash = code.PhoneCodeHash
		c.setStage("code", "")
		return nil
	case *tg.AuthSentCodeSuccess:
		c.markAuthorized(ctx, td)
		return nil
	default:
		return errors.New("Telegram could not deliver a sign-in code; try QR sign-in")
	}
}

func (c *GotdClient) LoginCode(ctx context.Context, code string) error {
	c.actions.Lock()
	defer c.actions.Unlock()
	c.mu.RLock()
	td, stage := c.client, c.status.Stage
	c.mu.RUnlock()
	if td == nil || stage != "code" {
		return errors.New("code verification is not available in the current stage")
	}
	_, err := td.Auth().SignIn(ctx, c.phone, strings.TrimSpace(code), c.codeHash)
	if errors.Is(err, auth.ErrPasswordAuthNeeded) {
		c.phone = ""
		c.codeHash = ""
		c.setStage("password", "")
		return nil
	}
	if err != nil {
		if tgerr.Is(err, "PHONE_CODE_EXPIRED") {
			c.phone = ""
			c.codeHash = ""
			c.setStage("method", "Code expired. Request another code.")
		}
		return errors.New("invalid or expired Telegram sign-in code")
	}
	c.phone = ""
	c.codeHash = ""
	c.markAuthorized(ctx, td)
	return nil
}

func (c *GotdClient) LoginPassword(ctx context.Context, password string) error {
	c.actions.Lock()
	defer c.actions.Unlock()
	c.mu.RLock()
	td, stage := c.client, c.status.Stage
	c.mu.RUnlock()
	if td == nil || stage != "password" {
		return errors.New("2FA password step is not available in the current stage")
	}
	if _, err := td.Auth().Password(ctx, password); err != nil {
		return errors.New("incorrect Telegram 2FA password")
	}
	c.markAuthorized(ctx, td)
	return nil
}

func (c *GotdClient) LoginQR(_ context.Context) error {
	c.actions.Lock()
	defer c.actions.Unlock()
	c.mu.RLock()
	td, stage, qr, svcCtx := c.client, c.status.Stage, c.qrToken, c.ctx
	c.mu.RUnlock()
	if td == nil || stage != "method" {
		return errors.New("QR sign-in is not available in the current stage")
	}
	c.setStage("qr", "")
	go func() {
		_, err := td.QR().Auth(svcCtx, qr, func(_ context.Context, tok qrlogin.Token) error {
			pngBytes, err := renderQRPNG(tok.URL())
			if err != nil {
				return err
			}
			c.mu.Lock()
			if c.status.Stage == "qr" {
				c.status.QR = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
			}
			c.mu.Unlock()
			return nil
		})
		if svcCtx.Err() != nil {
			return
		}
		if tgerr.Is(err, "SESSION_PASSWORD_NEEDED") {
			c.setStage("password", "")
			return
		}
		if err != nil {
			c.setStage("method", "QR sign-in failed. Try again.")
			return
		}
		c.markAuthorized(svcCtx, td)
	}()
	return nil
}

func (c *GotdClient) markAuthorized(ctx context.Context, td *gotd.Client) {
	c.refreshPremiumStatus(ctx, td)
	c.mu.RLock()
	hasChannel := c.cfg.PrimaryChannel != ""
	c.mu.RUnlock()
	if hasChannel {
		c.setStage("ready", "")
	} else {
		c.setStage("channel", "")
	}
}

func usablePrivateChannel(ch *tg.Channel) bool {
	if ch == nil || ch.Left || !ch.Broadcast || ch.Username != "" || (!ch.Creator && !ch.AdminRights.PostMessages) {
		return false
	}
	for _, u := range ch.Usernames {
		if u.Active {
			return false
		}
	}
	return true
}

func (c *GotdClient) fetchPrivateChannels(ctx context.Context) ([]*tg.Channel, error) {
	c.mu.RLock()
	td, stage := c.client, c.status.Stage
	c.mu.RUnlock()
	if td == nil || (stage != "channel" && stage != "ready") {
		return nil, errors.New("sign in before listing channels")
	}
	iter := dialogs.NewQueryBuilder(td.API()).GetDialogs().BatchSize(100).Iter()
	var out []*tg.Channel
	for iter.Next(ctx) {
		entry := iter.Value()
		peer, ok := entry.Peer.(*tg.InputPeerChannel)
		if !ok {
			continue
		}
		ch, _ := entry.Entities.Channel(peer.ChannelID)
		if usablePrivateChannel(ch) {
			out = append(out, ch)
		}
	}
	if iter.Err() != nil {
		return nil, errors.New("could not list private Telegram channels")
	}
	return out, nil
}

func (c *GotdClient) ListChannels(ctx context.Context) ([]Channel, error) {
	chs, err := c.fetchPrivateChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Channel, 0, len(chs))
	for _, ch := range chs {
		out = append(out, Channel{
			ID:        strconv.FormatInt(ch.ID, 10),
			Title:     ch.Title,
			IsPrivate: true,
		})
	}
	return out, nil
}

func (c *GotdClient) CreateChannel(ctx context.Context, title string) (Channel, error) {
	c.actions.Lock()
	defer c.actions.Unlock()
	title = strings.TrimSpace(title)
	if title == "" || len([]rune(title)) > 128 {
		return Channel{}, errors.New("channel title must be 1 to 128 characters")
	}
	c.mu.RLock()
	td, stage := c.client, c.status.Stage
	c.mu.RUnlock()
	if td == nil || (stage != "channel" && stage != "ready") {
		return Channel{}, errors.New("sign in before creating a storage channel")
	}
	res, err := td.API().ChannelsCreateChannel(ctx, &tg.ChannelsCreateChannelRequest{
		Broadcast: true,
		Title:     title,
		About:     "Private TeleDrive encrypted storage channel",
	})
	if err != nil {
		return Channel{}, errors.New("Telegram could not create the private channel")
	}
	var created *tg.Channel
	if chats, ok := res.(interface{ GetChats() []tg.ChatClass }); ok {
		for _, item := range chats.GetChats() {
			if ch, ok := item.(*tg.Channel); ok && usablePrivateChannel(ch) {
				created = ch
				break
			}
		}
	}
	if created == nil {
		return Channel{}, errors.New("created channel could not be verified as private")
	}
	return c.persistSelectedChannel(created)
}

func (c *GotdClient) SelectChannel(ctx context.Context, channelID string) (Channel, error) {
	c.actions.Lock()
	defer c.actions.Unlock()
	chs, err := c.fetchPrivateChannels(ctx)
	if err != nil {
		return Channel{}, err
	}
	for _, ch := range chs {
		if strconv.FormatInt(ch.ID, 10) == channelID {
			return c.persistSelectedChannel(ch)
		}
	}
	return Channel{}, errors.New("select a private broadcast channel where you can post")
}

func (c *GotdClient) persistSelectedChannel(ch *tg.Channel) (Channel, error) {
	idStr := strconv.FormatInt(ch.ID, 10)
	peer := ch.AsInputPeer()
	c.mu.Lock()
	if c.cfg.AllowedChannels == nil {
		c.cfg.AllowedChannels = make(map[string]savedPeer)
	}
	c.cfg.AllowedChannels[idStr] = savedPeer{
		ChannelID:  peer.ChannelID,
		AccessHash: peer.AccessHash,
		Title:      ch.Title,
	}
	if c.cfg.PrimaryChannel == "" {
		c.cfg.PrimaryChannel = idStr
	}
	if err := c.saveConfigLocked(); err != nil {
		c.mu.Unlock()
		return Channel{}, errors.New("could not persist channel selection")
	}
	c.status.Stage = "ready"
	c.status.ChannelID = c.cfg.PrimaryChannel
	c.status.ChannelTitle = c.cfg.AllowedChannels[c.cfg.PrimaryChannel].Title
	c.mu.Unlock()
	return Channel{ID: idStr, Title: ch.Title, IsPrivate: true}, nil
}

func (c *GotdClient) SetChannelUpdateHandler(fn func(channelID string)) {
	c.mu.Lock()
	c.onChannelUpdate = fn
	c.mu.Unlock()
}

func (c *GotdClient) notifyChannelUpdate(channelID string) {
	if !c.IsChannelAllowed(channelID) {
		return
	}
	c.mu.RLock()
	fn := c.onChannelUpdate
	c.mu.RUnlock()
	if fn != nil {
		go fn(channelID)
	}
}

func (c *GotdClient) RegisterAllowedChannel(channelID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg.AllowedChannels == nil {
		c.cfg.AllowedChannels = make(map[string]savedPeer)
	}
	if _, exists := c.cfg.AllowedChannels[channelID]; !exists {
		if id, err := strconv.ParseInt(channelID, 10, 64); err == nil {
			c.cfg.AllowedChannels[channelID] = savedPeer{ChannelID: id}
		}
	}
}

func (c *GotdClient) IsChannelAllowed(channelID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.cfg.AllowedChannels[channelID]
	return ok
}

func (c *GotdClient) scopedPeer(ctx context.Context, channelID string) (*gotd.Client, *tg.InputPeerChannel, error) {
	c.mu.RLock()
	td := c.client
	stage := c.status.Stage
	sp, ok := c.cfg.AllowedChannels[channelID]
	c.mu.RUnlock()
	if td == nil || stage != "ready" {
		return nil, nil, ErrNotConnected
	}
	if !ok {
		return nil, nil, ErrChannelNotAllowed
	}
	peer := &tg.InputPeerChannel{ChannelID: sp.ChannelID, AccessHash: sp.AccessHash}
	res, err := td.API().ChannelsGetChannels(ctx, []tg.InputChannelClass{&tg.InputChannel{ChannelID: peer.ChannelID, AccessHash: peer.AccessHash}})
	if err != nil {
		return nil, nil, errors.New("could not verify configured storage channel")
	}
	for _, chat := range res.GetChats() {
		if ch, ok := chat.(*tg.Channel); ok && ch.ID == peer.ChannelID && usablePrivateChannel(ch) {
			return td, peer, nil
		}
	}
	return nil, nil, errors.New("storage channel must remain private and writable")
}

func telegramFilenameForKey(objectKey string) string {
	sum := sha256.Sum256([]byte(objectKey))
	short := hex.EncodeToString(sum[:12])
	switch {
	case strings.HasPrefix(objectKey, "manifest."):
		return "td1_m_" + short + ".json"
	case strings.HasPrefix(objectKey, "chunk."):
		return "td1_c_" + short + ".bin"
	case objectKey == "meta.recovery.age":
		return "td1_recovery.age"
	default:
		return "td1_o_" + short + ".bin"
	}
}

func objectKeyMatches(indexedKey, requestedKey string) bool {
	if indexedKey == requestedKey {
		return true
	}
	if len(indexedKey) >= 24 && strings.HasPrefix(requestedKey, indexedKey) {
		return true
	}
	return false
}

func parseObjectMessage(msg any, channelID int64) (string, *tg.Document, string, time.Time) {
	m, ok := msg.(*tg.Message)
	if !ok {
		return "", nil, "", time.Time{}
	}
	p, ok := m.PeerID.(*tg.PeerChannel)
	if !ok || p.ChannelID != channelID {
		return "", nil, "", time.Time{}
	}
	media, ok := m.Media.(*tg.MessageMediaDocument)
	if !ok {
		return "", nil, "", time.Time{}
	}
	doc, ok := media.Document.(*tg.Document)
	if !ok {
		return "", nil, "", time.Time{}
	}
	ts := time.Unix(int64(m.Date), 0).UTC()
	if strings.HasPrefix(m.Message, "tdkey:") {
		key := strings.TrimSpace(strings.TrimPrefix(m.Message, "tdkey:"))
		if objectKeyRegex.MatchString(key) {
			return key, doc, "", ts
		}
	}
	for _, attr := range doc.Attributes {
		if fn, ok := attr.(*tg.DocumentAttributeFilename); ok {
			name := fn.FileName
			if key, valid := strings.CutPrefix(name, filenamePrefix); valid && objectKeyRegex.MatchString(key) {
				return key, doc, m.Message, ts
			}
			if rest, valid := strings.CutPrefix(name, "td1_m_"); valid {
				return "manifest." + rest, doc, m.Message, ts
			}
			if rest, valid := strings.CutPrefix(name, "teledrive_v1_manifest_"); valid {
				return "manifest." + rest, doc, m.Message, ts
			}
			if rest, valid := strings.CutPrefix(name, "teledrive_v1_chunk_"); valid {
				return "chunk." + strings.Replace(rest, "_", ".", 1), doc, m.Message, ts
			}
			if name == "td1_recovery.age" || strings.HasPrefix(name, "teledrive_v1_meta_recovery") {
				return "meta.recovery.age", doc, m.Message, ts
			}
		}
	}
	return "", nil, "", time.Time{}
}

func (c *GotdClient) refreshChannelIndex(ctx context.Context, td *gotd.Client, channelID string, peer *tg.InputPeerChannel) ([]RemoteMessage, error) {
	idx := make(map[string]int)
	var msgs []RemoteMessage
	iter := messages.NewQueryBuilder(td.API()).GetHistory(peer).BatchSize(100).Iter()
	for iter.Next(ctx) {
		m := iter.Value().Msg
		key, doc, caption, ts := parseObjectMessage(m, peer.ChannelID)
		if key == "" {
			continue
		}
		if _, exists := idx[key]; !exists {
			idx[key] = m.GetID()
			size := doc.Size
			if doc.MimeType == emptyMimeType && size == 1 {
				size = 0
			}
			msgs = append(msgs, RemoteMessage{
				MessageID: m.GetID(),
				ChannelID: channelID,
				ObjectKey: key,
				Caption:   caption,
				Size:      size,
				Timestamp: ts,
			})
		}
	}
	if iter.Err() != nil {
		return nil, errors.New("could not read Telegram channel history")
	}
	c.indexes[channelID] = idx
	return msgs, nil
}

func (c *GotdClient) ListObjects(ctx context.Context, channelID, prefix string) ([]RemoteMessage, error) {
	c.indexMu.Lock()
	defer c.indexMu.Unlock()
	td, peer, err := c.scopedPeer(ctx, channelID)
	if err != nil {
		return nil, err
	}
	all, err := c.refreshChannelIndex(ctx, td, channelID, peer)
	if err != nil {
		return nil, err
	}
	out := make([]RemoteMessage, 0, len(all))
	for _, item := range all {
		if strings.HasPrefix(item.ObjectKey, prefix) {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MessageID < out[j].MessageID })
	return out, nil
}

func (c *GotdClient) UploadObject(ctx context.Context, channelID, objectKey, caption string, src io.Reader, size int64, onProgress func(int64)) (RemoteMessage, error) {
	if !objectKeyRegex.MatchString(objectKey) {
		return RemoteMessage{}, errors.New("invalid object key")
	}
	c.mu.RLock()
	maxSize := c.status.MaxFileSizeBytes
	c.mu.RUnlock()
	if size < 0 || size > maxSize {
		return RemoteMessage{}, fmt.Errorf("object size exceeds Telegram limit (%d bytes)", maxSize)
	}

	c.indexMu.Lock()
	defer c.indexMu.Unlock()
	td, peer, err := c.scopedPeer(ctx, channelID)
	if err != nil {
		return RemoteMessage{}, err
	}
	if c.indexes[channelID] == nil {
		if _, err := c.refreshChannelIndex(ctx, td, channelID, peer); err != nil {
			return RemoteMessage{}, err
		}
	}
	if msgID, exists := c.indexes[channelID][objectKey]; exists {
		return RemoteMessage{
			MessageID: msgID,
			ChannelID: channelID,
			ObjectKey: objectKey,
			Caption:   caption,
			Size:      size,
			Timestamp: time.Now().UTC(),
		}, nil
	}

	mime := "application/octet-stream"
	uploadSize := size
	reader := src
	if size == 0 {
		reader = bytes.NewReader([]byte{0})
		uploadSize = 1
		mime = emptyMimeType
	}
	if onProgress != nil {
		reader = &progressReader{r: reader, onProgress: onProgress}
	}

	filename := telegramFilenameForKey(objectKey)
	wireCaption := caption
	if wireCaption == "" || objectKey == "meta.recovery.age" {
		wireCaption = "tdkey:" + objectKey
	}
	inputFile, err := uploader.NewUploader(td.API()).WithThreads(1).Upload(ctx, uploader.NewUpload(filename, reader, uploadSize))
	if err != nil {
		return RemoteMessage{}, errors.New("upload interrupted before channel commit; retry transfer")
	}

	sum := sha256.Sum256([]byte(fmt.Sprintf("teledrive/v1/%d/%s", peer.ChannelID, objectKey)))
	randomID := int64(binary.BigEndian.Uint64(sum[:8]))

	updates, err := td.API().MessagesSendMedia(ctx, &tg.MessagesSendMediaRequest{
		Peer:     peer,
		Silent:   true,
		RandomID: randomID,
		Message:  wireCaption,
		Media: &tg.InputMediaUploadedDocument{
			File:      inputFile,
			ForceFile: true,
			MimeType:  mime,
			Attributes: []tg.DocumentAttributeClass{
				&tg.DocumentAttributeFilename{FileName: filename},
			},
		},
	})
	if err != nil {
		c.indexes[channelID] = nil
		return RemoteMessage{}, errors.New("channel commit not confirmed; retry to reconcile")
	}

	var msgID int
	if u, ok := updates.(*tg.UpdateShortSentMessage); ok {
		msgID = u.ID
	} else if u, ok := updates.(interface{ GetUpdates() []tg.UpdateClass }); ok {
		for _, upd := range u.GetUpdates() {
			if nm, ok := upd.(*tg.UpdateNewChannelMessage); ok {
				if k, _, _, _ := parseObjectMessage(nm.Message, peer.ChannelID); k == objectKey {
					msgID = nm.Message.GetID()
					break
				}
			}
		}
	}
	if msgID != 0 {
		c.indexes[channelID][objectKey] = msgID
	} else {
		c.indexes[channelID] = nil
	}
	return RemoteMessage{
		MessageID: msgID,
		ChannelID: channelID,
		ObjectKey: objectKey,
		Caption:   caption,
		Size:      size,
		Timestamp: time.Now().UTC(),
	}, nil
}

func (c *GotdClient) DownloadObject(ctx context.Context, channelID, objectKey string, dst io.Writer, onProgress func(int64)) error {
	if !objectKeyRegex.MatchString(objectKey) {
		return errors.New("invalid object key")
	}
	c.indexMu.Lock()
	td, peer, err := c.scopedPeer(ctx, channelID)
	if err == nil && c.indexes[channelID] == nil {
		_, err = c.refreshChannelIndex(ctx, td, channelID, peer)
	}
	var msgID int
	var ok bool
	if err == nil {
		msgID, ok = c.indexes[channelID][objectKey]
		if !ok {
			for k, id := range c.indexes[channelID] {
				if objectKeyMatches(k, objectKey) {
					msgID = id
					ok = true
					break
				}
			}
		}
	}
	c.indexMu.Unlock()
	if err != nil {
		return err
	}
	if !ok {
		return ErrObjectNotFound
	}

	res, err := td.API().ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
		Channel: &tg.InputChannel{ChannelID: peer.ChannelID, AccessHash: peer.AccessHash},
		ID:      []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}},
	})
	if err != nil {
		return errors.New("could not read stored document from Telegram")
	}
	modified, ok := res.AsModified()
	if !ok {
		return ErrObjectNotFound
	}
	for _, msg := range modified.GetMessages() {
		k, doc, _, _ := parseObjectMessage(msg, peer.ChannelID)
		if !objectKeyMatches(k, objectKey) {
			continue
		}
		if doc.MimeType == emptyMimeType && doc.Size == 1 {
			return nil
		}
		api := td.API()
		if doc.DCID != td.Config().ThisDC {
			conn, err := td.DC(ctx, doc.DCID, 1)
			if err != nil {
				return errors.New("could not reach Telegram document data center")
			}
			defer conn.Close()
			api = tg.NewClient(floodWaitMiddleware(conn))
		}
		writer := dst
		if onProgress != nil {
			writer = &progressWriter{w: dst, onProgress: onProgress}
		}
		if _, err := downloader.NewDownloader().Download(api, doc.AsInputDocumentFileLocation()).Stream(ctx, writer); err != nil {
			return errors.New("download interrupted; retry transfer")
		}
		return nil
	}
	return ErrObjectNotFound
}

func (c *GotdClient) DeleteObjects(ctx context.Context, channelID string, objectKeys []string) error {
	if len(objectKeys) == 0 {
		return nil
	}
	c.indexMu.Lock()
	td, peer, err := c.scopedPeer(ctx, channelID)
	if err == nil && c.indexes[channelID] == nil {
		_, err = c.refreshChannelIndex(ctx, td, channelID, peer)
	}
	if err != nil {
		c.indexMu.Unlock()
		return err
	}

	seenIDs := make(map[int]struct{})
	var msgIDs []int
	var matchedKeys []string
	for _, want := range objectKeys {
		if id, ok := c.indexes[channelID][want]; ok {
			if _, dup := seenIDs[id]; !dup {
				seenIDs[id] = struct{}{}
				msgIDs = append(msgIDs, id)
			}
			matchedKeys = append(matchedKeys, want)
			continue
		}
		for k, id := range c.indexes[channelID] {
			if objectKeyMatches(k, want) {
				if _, dup := seenIDs[id]; !dup {
					seenIDs[id] = struct{}{}
					msgIDs = append(msgIDs, id)
				}
				matchedKeys = append(matchedKeys, k)
			}
		}
	}
	c.indexMu.Unlock()

	if len(msgIDs) == 0 {
		return nil
	}

	const batchSize = 100
	for i := 0; i < len(msgIDs); i += batchSize {
		end := i + batchSize
		if end > len(msgIDs) {
			end = len(msgIDs)
		}
		if _, err := td.API().ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{
			Channel: &tg.InputChannel{ChannelID: peer.ChannelID, AccessHash: peer.AccessHash},
			ID:      msgIDs[i:end],
		}); err != nil {
			return errors.New("could not delete messages from Telegram channel")
		}
	}

	c.indexMu.Lock()
	for _, k := range matchedKeys {
		delete(c.indexes[channelID], k)
	}
	c.indexMu.Unlock()
	return nil
}

func (c *GotdClient) stopLocked() {
	if c.done != nil {
		c.cancel()
		<-c.done
		c.done = nil
	}
}

func (c *GotdClient) Close() error {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	c.stopLocked()
	return nil
}

func (c *GotdClient) Disconnect(ctx context.Context) error {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	c.actions.Lock()
	defer c.actions.Unlock()

	c.mu.RLock()
	td := c.client
	channels := make([]string, 0, len(c.cfg.AllowedChannels))
	for id := range c.cfg.AllowedChannels {
		channels = append(channels, id)
	}
	c.mu.RUnlock()

	var result error
	if td == nil {
		if _, err := os.Stat(filepath.Join(c.dataDir, sessionFile)); !errors.Is(err, os.ErrNotExist) {
			result = ErrRevocationFailed
		}
	} else {
		tCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := td.API().AuthLogOut(tCtx)
		cancel()
		if err != nil && !auth.IsUnauthorized(err) {
			result = fmt.Errorf("%w: %v", ErrRevocationFailed, err)
		}
	}

	c.stopLocked()

	c.mu.Lock()
	c.client = nil
	c.cfg = connectionConfig{}
	c.masterKey = nil
	c.phone = ""
	c.codeHash = ""
	c.status = AuthStatus{Stage: "credentials", MaxFileSizeBytes: StandardMaxFileSize}
	c.mu.Unlock()

	c.indexMu.Lock()
	c.indexes = make(map[string]map[string]int)
	c.indexMu.Unlock()

	for _, name := range []string{sessionFile, connFile} {
		if err := os.Remove(filepath.Join(c.dataDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}
	if err := c.cryptoSvc.DeleteMasterKey(); err != nil {
		result = errors.Join(result, err)
	}
	for _, chID := range channels {
		if err := c.cryptoSvc.DeleteDriveIdentity(chID); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

func renderQRPNG(content string) ([]byte, error) {
	code, err := qr.Encode(content, qr.M)
	if err != nil {
		return nil, err
	}
	const (
		scale  = 8
		border = 2
	)
	total := (code.Size + border*2) * scale
	img := image.NewRGBA(image.Rect(0, 0, total, total))
	for y := 0; y < total; y++ {
		for x := 0; x < total; x++ {
			img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	black := color.RGBA{0, 0, 0, 255}
	for my := 0; my < code.Size; my++ {
		for mx := 0; mx < code.Size; mx++ {
			if code.Black(mx, my) {
				x0 := (mx + border) * scale
				y0 := (my + border) * scale
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						img.SetRGBA(x0+dx, y0+dy, black)
					}
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
