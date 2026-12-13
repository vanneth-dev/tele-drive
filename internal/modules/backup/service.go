package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/google/uuid"

	"localdrive/internal/modules/files"
	"localdrive/internal/platform"
)

var ErrRestoreTargetExists = errors.New("destination file already exists; choose a new destination path to avoid overwriting")

type Service struct {
	repo     *Repository
	filesSvc *files.Service
	mu       sync.Mutex
	watcher  *fsnotify.Watcher
	cancel   context.CancelFunc
}

func NewService(repo *Repository, filesSvc *files.Service) *Service {
	return &Service{
		repo:     repo,
		filesSvc: filesSvc,
	}
}

func (s *Service) ApproveFolder(driveID, localPath string) (Folder, error) {
	abs, err := filepath.Abs(localPath)
	if err != nil {
		return Folder{}, err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return Folder{}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return Folder{}, err
	}
	if !info.IsDir() {
		return Folder{}, errors.New("approved path must be a directory")
	}
	f := Folder{
		ID:                  uuid.NewString(),
		DriveID:             driveID,
		LocalPath:           resolved,
		ScheduleIntervalSec: 300,
		Exclusions:          []string{".DS_Store", "*.tmp", ".git"},
		Enabled:             true,
		CreatedAt:           time.Now().UTC(),
	}
	if err := s.repo.Create(f); err != nil {
		return Folder{}, err
	}
	s.watchDirectory(resolved)
	return f, nil
}

func (s *Service) List() ([]Folder, error) {
	return s.repo.List()
}

func (s *Service) UpdateConfig(id string, scheduleSec int, exclusions []string, enabled bool) (Folder, error) {
	if scheduleSec < 10 {
		scheduleSec = 10
	}
	if exclusions == nil {
		exclusions = []string{}
	}
	if err := s.repo.UpdateConfig(id, scheduleSec, exclusions, enabled); err != nil {
		return Folder{}, err
	}
	return s.repo.GetByID(id)
}

func (s *Service) Remove(id string) error {
	return s.repo.Delete(id)
}

func (s *Service) Start(parent context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	s.watcher = watcher
	s.cancel = cancel

	folders, err := s.repo.List()
	if err == nil {
		for _, f := range folders {
			if f.Enabled {
				s.addWatchTree(watcher, f.LocalPath)
			}
		}
	}

	go func() {
		_, _ = s.ReconcileAll(ctx)
	}()

	go s.watchLoop(ctx, watcher)
	go s.scheduleLoop(ctx)
	return nil
}

func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.watcher != nil {
		_ = s.watcher.Close()
		s.watcher = nil
	}
}

func (s *Service) watchDirectory(dir string) {
	s.mu.Lock()
	w := s.watcher
	s.mu.Unlock()
	if w != nil {
		s.addWatchTree(w, dir)
	}
}

func (s *Service) addWatchTree(w *fsnotify.Watcher, root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			isLink, _ := platform.IsSymlinkOrJunction(p)
			if isLink {
				return filepath.SkipDir
			}
			_ = w.Add(p)
		}
		return nil
	})
}

func (s *Service) watchLoop(ctx context.Context, watcher *fsnotify.Watcher) {
	debounce := time.NewTimer(time.Hour)
	debounce.Stop()
	pending := false

	for {
		select {
		case <-ctx.Done():
			debounce.Stop()
			return
		case ev, ok := <-watcher.Events:
			if !ok {
				return
			}
			if ev.Has(fsnotify.Create) {
				if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
					isLink, _ := platform.IsSymlinkOrJunction(ev.Name)
					if !isLink {
						_ = watcher.Add(ev.Name)
					}
				}
			}
			if ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) || ev.Has(fsnotify.Rename) {
				if !pending {
					pending = true
					debounce.Reset(2 * time.Second)
				}
			}
		case _, ok := <-watcher.Errors:
			if !ok {
				return
			}
		case <-debounce.C:
			pending = false
			_, _ = s.ReconcileAll(ctx)
		}
	}
}

func (s *Service) scheduleLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			folders, err := s.repo.List()
			if err != nil {
				continue
			}
			now := time.Now().UTC()
			for _, f := range folders {
				if !f.Enabled {
					continue
				}
				if f.LastSyncAt != "" {
					if last, err := time.Parse(time.RFC3339Nano, f.LastSyncAt); err == nil {
						if now.Sub(last) < time.Duration(f.ScheduleIntervalSec)*time.Second {
							continue
						}
					}
				}
				_, _ = s.SyncFolder(ctx, f.ID)
			}
		}
	}
}

func (s *Service) ReconcileAll(ctx context.Context) ([]SyncResult, error) {
	folders, err := s.repo.List()
	if err != nil {
		return nil, err
	}
	var results []SyncResult
	for _, f := range folders {
		if !f.Enabled {
			continue
		}
		res, err := s.SyncFolder(ctx, f.ID)
		if err == nil {
			results = append(results, res)
		}
	}
	return results, nil
}

func (s *Service) SyncFolder(ctx context.Context, folderID string) (SyncResult, error) {
	folder, err := s.repo.GetByID(folderID)
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{FolderID: folder.ID}
	rootPrefix := "backups/" + filepath.Base(folder.LocalPath)

	err = filepath.WalkDir(folder.LocalPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			res.Errors++
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p == folder.LocalPath {
			return nil
		}
		isLink, err := platform.IsSymlinkOrJunction(p)
		if err != nil || isLink {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		relOS, err := filepath.Rel(folder.LocalPath, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(relOS)
		if isExcluded(relSlash, d.Name(), folder.Exclusions) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}

		if _, err := platform.SafeJoin(folder.LocalPath, relSlash); err != nil {
			res.Errors++
			return nil
		}

		remotePath := path.Join(rootPrefix, relSlash)
		if _, err := platform.ValidateRelativePath(remotePath); err != nil {
			res.Errors++
			return nil
		}

		info, err := d.Info()
		if err != nil {
			res.Errors++
			return nil
		}

		localHash, err := hashFile(p)
		if err != nil {
			res.Errors++
			return nil
		}

		if existing, err := s.filesSvc.GetByPath(folder.DriveID, remotePath); err == nil {
			if existing.Hash == localHash && existing.Size == info.Size() {
				res.Skipped++
				return nil
			}
		}

		f, err := os.Open(p)
		if err != nil {
			res.Errors++
			return nil
		}
		_, _, uploadErr := s.filesSvc.Upload(ctx, folder.DriveID, remotePath, "", f, info.Size())
		f.Close()
		if uploadErr != nil {
			res.Errors++
			return nil
		}
		res.Uploaded++
		return nil
	})
	if err != nil {
		return res, err
	}
	_ = s.repo.UpdateLastSync(folder.ID, time.Now().UTC())
	return res, nil
}

func (s *Service) RestoreVersionToFolder(ctx context.Context, folderID, versionID, destRelPath string) (string, error) {
	folder, err := s.repo.GetByID(folderID)
	if err != nil {
		return "", err
	}
	destAbs, err := platform.SafeJoin(folder.LocalPath, destRelPath)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(destAbs); err == nil {
		return "", ErrRestoreTargetExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	if err := os.MkdirAll(filepath.Dir(destAbs), 0o700); err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp(filepath.Dir(destAbs), ".teledrive-restore-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := s.filesSvc.DownloadVersion(ctx, folder.DriveID, versionID, tmp); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	if _, err := os.Lstat(destAbs); err == nil {
		return "", ErrRestoreTargetExists
	}
	if err := os.Rename(tmpPath, destAbs); err != nil {
		return "", err
	}
	cleanup = false
	return destAbs, nil
}

func isExcluded(relPath, baseName string, patterns []string) bool {
	for _, pat := range patterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if matched, _ := path.Match(pat, baseName); matched {
			return true
		}
		if matched, _ := path.Match(pat, relPath); matched {
			return true
		}
		if strings.HasPrefix(relPath, pat+"/") || relPath == pat {
			return true
		}
	}
	return false
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
