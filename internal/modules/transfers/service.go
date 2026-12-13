package transfers

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

type Service struct {
	repo *Repository
	mu   sync.Mutex
	subs map[chan Transfer]struct{}
}

func NewService(repo *Repository) *Service {
	return &Service{
		repo: repo,
		subs: make(map[chan Transfer]struct{}),
	}
}

func (s *Service) Start(kind, driveID, filePath string, total int64) Transfer {
	t := Transfer{
		ID:         uuid.NewString(),
		Kind:       kind,
		DriveID:    driveID,
		FilePath:   filePath,
		Status:     "running",
		BytesTotal: total,
		UpdatedAt:  time.Now().UTC(),
	}
	s.repo.Upsert(t)
	s.broadcast(t)
	return t
}

func (s *Service) Progress(id string, done, total int64) {
	s.update(id, func(t *Transfer) {
		t.BytesDone = done
		if total > 0 {
			t.BytesTotal = total
		}
		t.Status = "running"
		t.UpdatedAt = time.Now().UTC()
	})
}

func (s *Service) Complete(id string, total int64) {
	s.update(id, func(t *Transfer) {
		t.BytesDone = total
		t.BytesTotal = total
		t.Status = "completed"
		t.Error = ""
		t.UpdatedAt = time.Now().UTC()
	})
}

func (s *Service) Fail(id string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	s.update(id, func(t *Transfer) {
		t.Status = "failed"
		t.Error = msg
		t.UpdatedAt = time.Now().UTC()
	})
}

func (s *Service) update(id string, fn func(*Transfer)) {
	s.repo.mu.Lock()
	t, ok := s.repo.items[id]
	if ok {
		fn(&t)
		s.repo.items[id] = t
	}
	s.repo.mu.Unlock()
	if ok {
		s.broadcast(t)
	}
}

func (s *Service) List() []Transfer {
	return s.repo.List()
}

func (s *Service) Subscribe() (<-chan Transfer, func()) {
	ch := make(chan Transfer, 32)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		close(ch)
		s.mu.Unlock()
	}
}

func (s *Service) broadcast(t Transfer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- t:
		default:
		}
	}
}
