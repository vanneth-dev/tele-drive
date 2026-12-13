package auth

import (
	"context"
	"os"

	"localdrive/internal/modules/drive"
	"localdrive/internal/platform"
	"localdrive/internal/telegram"
)

const personalSessionNotice = "A personal Telegram MTProto session technically has access to your Telegram cloud chats. TeleDrive strictly enforces your configured private storage channel ID(s) on the backend and never reads or writes other chats."

type Service struct {
	repo     *Repository
	tg       telegram.Adapter
	driveSvc *drive.Service
}

func NewService(repo *Repository, tg telegram.Adapter, driveSvc *drive.Service) *Service {
	return &Service{
		repo:     repo,
		tg:       tg,
		driveSvc: driveSvc,
	}
}

func (s *Service) Repo() *Repository {
	return s.repo
}

func (s *Service) Status(authenticated bool) StatusResponse {
	resp := StatusResponse{
		Authenticated: authenticated,
		Telegram:      s.tg.Status(),
		OS:            platform.OSName(),
		StopGuide:     platform.StopServiceInstructions(os.Getpid()),
		SessionNotice: personalSessionNotice,
	}
	if authenticated {
		resp.CSRFToken = s.repo.CSRFToken()
	}
	return resp
}

func (s *Service) Connect(ctx context.Context, apiID int, apiHash string) error {
	return s.tg.Start(ctx, apiID, apiHash)
}

func (s *Service) LoginPhone(ctx context.Context, phone string) error {
	return s.tg.LoginPhone(ctx, phone)
}

func (s *Service) LoginCode(ctx context.Context, code string) error {
	return s.tg.LoginCode(ctx, code)
}

func (s *Service) LoginPassword(ctx context.Context, password string) error {
	return s.tg.LoginPassword(ctx, password)
}

func (s *Service) LoginQR(ctx context.Context) error {
	return s.tg.LoginQR(ctx)
}

func (s *Service) ListChannels(ctx context.Context) ([]telegram.Channel, error) {
	return s.tg.ListChannels(ctx)
}

func (s *Service) CreateChannel(ctx context.Context, title string) (telegram.Channel, drive.Drive, error) {
	ch, err := s.tg.CreateChannel(ctx, title)
	if err != nil {
		return telegram.Channel{}, drive.Drive{}, err
	}
	d, err := s.driveSvc.EnsureDriveForChannel(ctx, ch.ID, ch.Title, false)
	if err != nil {
		return ch, drive.Drive{}, err
	}
	return ch, d, nil
}

func (s *Service) SelectChannel(ctx context.Context, channelID string) (telegram.Channel, drive.Drive, error) {
	ch, err := s.tg.SelectChannel(ctx, channelID)
	if err != nil {
		return telegram.Channel{}, drive.Drive{}, err
	}
	d, err := s.driveSvc.EnsureDriveForChannel(ctx, ch.ID, ch.Title, false)
	if err != nil {
		return ch, drive.Drive{}, err
	}
	return ch, d, nil
}

func (s *Service) Disconnect(ctx context.Context) error {
	err := s.tg.Disconnect(ctx)
	_ = s.driveSvc.ClearLocalState()
	return err
}
