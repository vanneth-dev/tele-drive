package drive

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"localdrive/internal/crypto"
	"localdrive/internal/telegram"
)

var bucketNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

type RebuildFunc func(ctx context.Context, d Drive) (int, error)

type Service struct {
	repo      *Repository
	tg        telegram.Adapter
	cryptoSvc *crypto.Service
	onRebuild RebuildFunc
}

func NewService(repo *Repository, tg telegram.Adapter, cryptoSvc *crypto.Service) *Service {
	return &Service{
		repo:      repo,
		tg:        tg,
		cryptoSvc: cryptoSvc,
	}
}

func (s *Service) SetRebuildHook(fn RebuildFunc) {
	s.onRebuild = fn
}

func (s *Service) RegisterAllowedChannels() error {
	drives, err := s.repo.List()
	if err != nil {
		return err
	}
	for _, d := range drives {
		s.tg.RegisterAllowedChannel(d.ChannelID)
	}
	return nil
}

func (s *Service) EnsureDriveForChannel(ctx context.Context, channelID, name string, encrypted bool) (Drive, error) {
	if existing, err := s.repo.GetByChannelID(channelID); err == nil {
		s.tg.RegisterAllowedChannel(existing.ChannelID)
		existing.Unlocked = !existing.Encrypted || s.cryptoSvc.HasDriveIdentity(existing.ChannelID)
		return existing, nil
	}
	cleanName := sanitizeDriveName(name)
	if cleanName == "" {
		cleanName = "drive-" + channelID
	}
	if _, err := s.repo.GetByName(cleanName); err == nil {
		cleanName = cleanName + "-" + channelID
	}
	st := s.tg.Status()
	maxSize := st.MaxFileSizeBytes
	if maxSize <= 0 {
		maxSize = telegram.StandardMaxFileSize
	}
	d := Drive{
		ID:          uuid.NewString(),
		Name:        cleanName,
		ChannelID:   channelID,
		Encrypted:   encrypted,
		MaxFileSize: maxSize,
		ChunkSize:   telegram.DefaultChunkSize,
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.repo.Create(d); err != nil {
		return Drive{}, err
	}
	s.tg.RegisterAllowedChannel(d.ChannelID)
	d.Unlocked = !d.Encrypted || s.cryptoSvc.HasDriveIdentity(d.ChannelID)
	return d, nil
}

func (s *Service) CreateBucketDrive(ctx context.Context, name string) (Drive, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !bucketNamePattern.MatchString(name) {
		return Drive{}, errors.New("bucket name must be 3-63 lowercase letters, digits, dots, or hyphens")
	}
	if existing, err := s.repo.GetByName(name); err == nil {
		existing.Unlocked = !existing.Encrypted || s.cryptoSvc.HasDriveIdentity(existing.ChannelID)
		return existing, nil
	}
	ch, err := s.tg.CreateChannel(ctx, "TeleDrive: "+name)
	if err != nil {
		return Drive{}, err
	}
	return s.EnsureDriveForChannel(ctx, ch.ID, name, false)
}

func (s *Service) EnableEncryption(ctx context.Context, driveID, passphrase string) (Drive, error) {
	d, err := s.repo.GetByID(driveID)
	if err != nil {
		return Drive{}, err
	}
	_, envelope, err := s.cryptoSvc.SetupDriveEncryption(d.ChannelID, passphrase)
	if err != nil {
		return Drive{}, err
	}
	if _, err := s.tg.UploadObject(ctx, d.ChannelID, RecoveryObjectKey, "teledrive-recovery-v1", bytes.NewReader(envelope), int64(len(envelope)), nil); err != nil {
		return Drive{}, err
	}
	if err := s.repo.UpdateEncrypted(d.ID, true); err != nil {
		return Drive{}, err
	}
	d.Encrypted = true
	d.Unlocked = true
	return d, nil
}

func (s *Service) RecoverEncryption(ctx context.Context, driveID, passphrase string) (Drive, error) {
	d, err := s.repo.GetByID(driveID)
	if err != nil {
		return Drive{}, err
	}
	var buf bytes.Buffer
	if err := s.tg.DownloadObject(ctx, d.ChannelID, RecoveryObjectKey, &buf, nil); err != nil {
		return Drive{}, errors.New("recovery key envelope not found in Telegram channel")
	}
	if _, err := s.cryptoSvc.RecoverDriveIdentity(d.ChannelID, buf.Bytes(), passphrase); err != nil {
		return Drive{}, err
	}
	if err := s.repo.UpdateEncrypted(d.ID, true); err != nil {
		return Drive{}, err
	}
	d.Encrypted = true
	d.Unlocked = true
	return d, nil
}

func (s *Service) List() ([]Drive, error) {
	drives, err := s.repo.List()
	if err != nil {
		return nil, err
	}
	for i := range drives {
		drives[i].Unlocked = !drives[i].Encrypted || s.cryptoSvc.HasDriveIdentity(drives[i].ChannelID)
	}
	return drives, nil
}

func (s *Service) GetByID(id string) (Drive, error) {
	d, err := s.repo.GetByID(id)
	if err != nil {
		return Drive{}, err
	}
	d.Unlocked = !d.Encrypted || s.cryptoSvc.HasDriveIdentity(d.ChannelID)
	return d, nil
}

func (s *Service) GetByName(name string) (Drive, error) {
	d, err := s.repo.GetByName(name)
	if err != nil {
		return Drive{}, err
	}
	d.Unlocked = !d.Encrypted || s.cryptoSvc.HasDriveIdentity(d.ChannelID)
	return d, nil
}

func (s *Service) GetDefault() (Drive, error) {
	drives, err := s.List()
	if err != nil {
		return Drive{}, err
	}
	if len(drives) == 0 {
		return Drive{}, ErrDriveNotFound
	}
	return drives[0], nil
}

func (s *Service) Rebuild(ctx context.Context, driveID string) (int, error) {
	d, err := s.GetByID(driveID)
	if err != nil {
		return 0, err
	}
	if s.onRebuild == nil {
		return 0, errors.New("rebuild handler not configured")
	}
	return s.onRebuild(ctx, d)
}

func (s *Service) GetConfig(key string) (string, error) {
	return s.repo.GetConfig(key)
}

func (s *Service) SetConfig(key, value string) error {
	return s.repo.SetConfig(key, value)
}

func (s *Service) ClearLocalState() error {
	return s.repo.DeleteAll()
}

func sanitizeDriveName(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	res := strings.Trim(b.String(), "-")
	if len(res) > 50 {
		res = res[:50]
	}
	if len(res) < 3 {
		return ""
	}
	return res
}
