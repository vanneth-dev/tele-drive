package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/google/uuid"

	"localdrive/internal/modules/files"
	"localdrive/internal/platform"
)

var ErrRestoreTargetExists = errors.New("destination file already exists; choose a new destination path to avoid overwriting")

type Service struct {
	repo      *Repository
	filesSvc  *files.Service
	mu        sync.Mutex
	syncMu    sync.Mutex
	syncing   atomic.Int32
	watcher   *fsnotify.Watcher
	cancel    context.CancelFunc
	triggerCh chan struct{}
}

func NewService(repo *Repository, filesSvc *files.Service) *Service {
	return &Service{
		repo:      repo,
		filesSvc:  filesSvc,
		triggerCh: make(chan struct{}, 1),
	}
}

// TriggerSync requests an immediate debounced sync across all enabled folders.
// Safe to call from Telegram real-time push updates or Cloud Web UI / S3 mutations.
func (s *Service) TriggerSync() {
	if s.syncing.Load() > 0 {
		return
	}
	select {
	case s.triggerCh <- struct{}{}:
	default:
	}
}

func (s *Service) ApproveFolder(driveID, localPath string) (Folder, error) {
	return s.ApproveFolderWithOptions(driveID, localPath, "", SyncModeBackup)
}

func (s *Service) ApproveFolderWithOptions(driveID, localPath, remotePrefix, syncMode string) (Folder, error) {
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
	cleanPrefix := normalizeRemotePrefix(remotePrefix, resolved)
	if _, err := platform.ValidateRelativePath(cleanPrefix); err != nil {
		return Folder{}, fmt.Errorf("invalid remote prefix %q: %w", remotePrefix, err)
	}
	mode := normalizeSyncMode(syncMode)

	// If this folder was already approved, update its cloud prefix / sync mode / enabled state idempotently.
	if existing, err := s.repo.GetByLocalPath(resolved); err == nil {
		if err := s.repo.UpdateConfig(existing.ID, existing.ScheduleIntervalSec, existing.Exclusions, true, mode, cleanPrefix); err != nil {
			return Folder{}, err
		}
		updated, err := s.repo.GetByID(existing.ID)
		if err != nil {
			return Folder{}, err
		}
		s.watchDirectory(resolved)
		return updated, nil
	} else if !errors.Is(err, ErrFolderNotFound) {
		return Folder{}, err
	}

	f := Folder{
		ID:                  uuid.NewString(),
		DriveID:             driveID,
		LocalPath:           resolved,
		RemotePrefix:        cleanPrefix,
		SyncMode:            mode,
		ScheduleIntervalSec: 30,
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

func (s *Service) UpdateConfig(id string, scheduleSec int, exclusions []string, enabled bool, syncMode, remotePrefix string) (Folder, error) {
	if scheduleSec < 10 {
		scheduleSec = 10
	}
	if exclusions == nil {
		exclusions = []string{}
	}
	if strings.TrimSpace(remotePrefix) != "" {
		clean := strings.Trim(strings.TrimSpace(remotePrefix), "/")
		if _, err := platform.ValidateRelativePath(clean); err != nil {
			return Folder{}, fmt.Errorf("invalid remote prefix %q: %w", remotePrefix, err)
		}
		remotePrefix = clean
	}
	if err := s.repo.UpdateConfig(id, scheduleSec, exclusions, enabled, syncMode, remotePrefix); err != nil {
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
	go s.triggerLoop(ctx)
	go s.scheduleLoop(ctx)
	return nil
}

func (s *Service) triggerLoop(ctx context.Context) {
	debounce := time.NewTimer(time.Hour)
	debounce.Stop()
	pending := false

	for {
		select {
		case <-ctx.Done():
			debounce.Stop()
			return
		case <-s.triggerCh:
			if !pending {
				pending = true
				debounce.Reset(800 * time.Millisecond)
			}
		case <-debounce.C:
			pending = false
			_, _ = s.ReconcileAll(ctx)
		}
	}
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
			if s.syncing.Load() > 0 {
				continue
			}
			base := filepath.Base(ev.Name)
			if strings.HasPrefix(base, ".teledrive-sync-") || strings.HasPrefix(base, ".teledrive-restore-") {
				continue
			}
			if ev.Has(fsnotify.Create) {
				if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
					isLink, _ := platform.IsSymlinkOrJunction(ev.Name)
					if !isLink {
						s.addWatchTree(watcher, ev.Name)
					}
				}
			}
			if ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) || ev.Has(fsnotify.Rename) || ev.Has(fsnotify.Remove) {
				if !pending {
					pending = true
					debounce.Reset(800 * time.Millisecond)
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
	ticker := time.NewTicker(15 * time.Second)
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

type localFileInfo struct {
	absPath string
	hash    string
	size    int64
	modTime time.Time
}

func (s *Service) SyncFolder(ctx context.Context, folderID string) (SyncResult, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.syncing.Add(1)
	defer s.syncing.Add(-1)

	folder, err := s.repo.GetByID(folderID)
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{FolderID: folder.ID}
	rootPrefix := normalizeRemotePrefix(folder.RemotePrefix, folder.LocalPath)
	mode := normalizeSyncMode(folder.SyncMode)

	// In bidirectional mode, first pull the latest cloud state so changes from other PCs are visible.
	if mode == SyncModeBidirectional {
		if _, err := s.filesSvc.SyncFromRemote(ctx, folder.DriveID); err != nil {
			return res, fmt.Errorf("sync from cloud failed: %w", err)
		}
	}

	localFiles := make(map[string]localFileInfo)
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
		if strings.HasPrefix(d.Name(), ".teledrive-sync-") || strings.HasPrefix(d.Name(), ".teledrive-restore-") {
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
		localFiles[relSlash] = localFileInfo{
			absPath: p,
			hash:    localHash,
			size:    info.Size(),
			modTime: info.ModTime().UTC(),
		}
		return nil
	})
	if err != nil {
		return res, err
	}

	// One-way backup mode (PC -> Cloud only)
	if mode == SyncModeBackup {
		for relSlash, lf := range localFiles {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			remotePath := path.Join(rootPrefix, relSlash)
			if existing, err := s.filesSvc.GetByPath(folder.DriveID, remotePath); err == nil {
				if existing.Hash == lf.hash && existing.Size == lf.size {
					res.Skipped++
					continue
				}
			}
			if _, err := s.uploadLocalFile(ctx, folder.DriveID, remotePath, lf); err != nil {
				res.Errors++
				continue
			}
			res.Uploaded++
		}
		_ = s.repo.UpdateLastSync(folder.ID, time.Now().UTC())
		return res, nil
	}

	// Bidirectional sync mode (PC(1) <=> Cloud <=> PC(2))
	allRemote, err := s.filesSvc.ListByPrefix(folder.DriveID, rootPrefix+"/")
	if err != nil {
		return res, err
	}
	remoteActive := make(map[string]files.FileEntry)
	prefixSlash := rootPrefix + "/"
	for _, rf := range allRemote {
		if !strings.HasPrefix(rf.FullPath, prefixSlash) {
			continue
		}
		relSlash := strings.TrimPrefix(rf.FullPath, prefixSlash)
		if relSlash == "" || isExcluded(relSlash, path.Base(relSlash), folder.Exclusions) {
			continue
		}
		remoteActive[relSlash] = rf
	}

	baseline, err := s.repo.ListSyncState(folder.ID)
	if err != nil {
		return res, err
	}

	pathSet := make(map[string]struct{}, len(localFiles)+len(remoteActive)+len(baseline))
	for k := range localFiles {
		pathSet[k] = struct{}{}
	}
	for k := range remoteActive {
		pathSet[k] = struct{}{}
	}
	for k := range baseline {
		pathSet[k] = struct{}{}
	}
	allPaths := make([]string, 0, len(pathSet))
	for k := range pathSet {
		allPaths = append(allPaths, k)
	}
	sort.Strings(allPaths)

	// Detect local renames/moves by matching content hash before uploading/trashing.
	// This avoids re-uploading identical bytes, preserves version history, and cleans up old empty folders.
	handledPaths := make(map[string]bool)
	removedByHash := make(map[string][]string)
	for _, relSlash := range allPaths {
		_, hasLocal := localFiles[relSlash]
		rf, hasRemote := remoteActive[relSlash]
		base, hasBase := baseline[relSlash]
		if !hasLocal && hasRemote && hasBase && base.LastHash == rf.Hash {
			removedByHash[rf.Hash] = append(removedByHash[rf.Hash], relSlash)
		}
	}
	var prunedCloudDirs []string
	for _, relSlash := range allPaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		lf, hasLocal := localFiles[relSlash]
		_, hasRemote := remoteActive[relSlash]
		_, hasBase := baseline[relSlash]
		if !hasLocal || hasRemote || hasBase {
			continue
		}
		cands := removedByHash[lf.hash]
		if len(cands) == 0 {
			continue
		}
		oldRel := cands[0]
		removedByHash[lf.hash] = cands[1:]

		oldRF := remoteActive[oldRel]
		newRemotePath := path.Join(rootPrefix, relSlash)
		if _, err := s.filesSvc.Rename(ctx, folder.DriveID, oldRF.ID, newRemotePath); err != nil {
			continue
		}
		_ = s.repo.DeleteSyncState(folder.ID, oldRel)
		_ = s.repo.UpsertSyncState(SyncStateEntry{
			FolderID:      folder.ID,
			RelPath:       relSlash,
			LastHash:      lf.hash,
			LastVersionID: oldRF.CurrentVersionID,
		})
		handledPaths[oldRel] = true
		handledPaths[relSlash] = true
		if oldDir := path.Dir(path.Join(rootPrefix, oldRel)); oldDir != "." && oldDir != rootPrefix {
			prunedCloudDirs = append(prunedCloudDirs, oldDir)
		}
		res.Skipped++
	}

	for _, relSlash := range allPaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if handledPaths[relSlash] {
			continue
		}
		lf, hasLocal := localFiles[relSlash]
		rf, hasRemote := remoteActive[relSlash]
		base, hasBase := baseline[relSlash]
		remotePath := path.Join(rootPrefix, relSlash)

		switch {
		case hasLocal && hasRemote:
			if lf.hash == rf.Hash && lf.size == rf.Size {
				_ = s.repo.UpsertSyncState(SyncStateEntry{
					FolderID:      folder.ID,
					RelPath:       relSlash,
					LastHash:      lf.hash,
					LastVersionID: rf.CurrentVersionID,
				})
				res.Skipped++
				continue
			}

			localChanged := !hasBase || lf.hash != base.LastHash
			remoteChanged := !hasBase || rf.Hash != base.LastHash

			if localChanged && !remoteChanged {
				// Only local PC modified the file -> upload to Cloud
				ver, err := s.uploadLocalFile(ctx, folder.DriveID, remotePath, lf)
				if err != nil {
					res.Errors++
					continue
				}
				_ = s.repo.UpsertSyncState(SyncStateEntry{
					FolderID:      folder.ID,
					RelPath:       relSlash,
					LastHash:      lf.hash,
					LastVersionID: ver.ID,
				})
				res.Uploaded++
			} else if !localChanged && remoteChanged {
				// Only Cloud (another PC) modified the file -> download to local PC
				if err := s.downloadRemoteFile(ctx, folder, relSlash, rf); err != nil {
					res.Errors++
					continue
				}
				_ = s.repo.UpsertSyncState(SyncStateEntry{
					FolderID:      folder.ID,
					RelPath:       relSlash,
					LastHash:      rf.Hash,
					LastVersionID: rf.CurrentVersionID,
				})
				res.Downloaded++
			} else if !hasBase && !lf.modTime.Before(rf.UpdatedAt) {
				// First sync with both present and local is newer -> upload local as new version (keeps remote in version history)
				ver, err := s.uploadLocalFile(ctx, folder.DriveID, remotePath, lf)
				if err != nil {
					res.Errors++
					continue
				}
				_ = s.repo.UpsertSyncState(SyncStateEntry{
					FolderID:      folder.ID,
					RelPath:       relSlash,
					LastHash:      lf.hash,
					LastVersionID: ver.ID,
				})
				res.Uploaded++
			} else {
				// True conflict: both PCs edited the file concurrently.
				// Preserve local edits as a conflict copy and pull remote version to relSlash.
				if err := saveConflictCopy(lf.absPath); err != nil {
					res.Errors++
					continue
				}
				if err := s.downloadRemoteFile(ctx, folder, relSlash, rf); err != nil {
					res.Errors++
					continue
				}
				_ = s.repo.UpsertSyncState(SyncStateEntry{
					FolderID:      folder.ID,
					RelPath:       relSlash,
					LastHash:      rf.Hash,
					LastVersionID: rf.CurrentVersionID,
				})
				res.Conflicts++
				res.Downloaded++
			}

		case hasLocal && !hasRemote:
			if hasBase && base.LastHash == lf.hash {
				// File was previously synced and is now gone from Cloud (trashed, permanently deleted,
				// or moved/renamed in Cloud or on another device) with no unsynced local edits -> remove locally.
				if err := os.Remove(lf.absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
					res.Errors++
					continue
				}
				pruneEmptyParentDirs(filepath.Dir(lf.absPath), folder.LocalPath)
				_ = s.repo.DeleteSyncState(folder.ID, relSlash)
				res.Deleted++
			} else {
				// New local file (or locally modified after remote delete) -> upload to Cloud
				ver, err := s.uploadLocalFile(ctx, folder.DriveID, remotePath, lf)
				if err != nil {
					res.Errors++
					continue
				}
				_ = s.repo.UpsertSyncState(SyncStateEntry{
					FolderID:      folder.ID,
					RelPath:       relSlash,
					LastHash:      lf.hash,
					LastVersionID: ver.ID,
				})
				res.Uploaded++
			}

		case !hasLocal && hasRemote:
			if hasBase && base.LastHash == rf.Hash {
				// Deleted locally on this PC since last sync, and untouched on Cloud -> trash in Cloud (preserves version history)
				if _, err := s.filesSvc.Trash(ctx, folder.DriveID, rf.ID); err != nil {
					res.Errors++
					continue
				}
				if oldDir := path.Dir(remotePath); oldDir != "." && oldDir != rootPrefix {
					prunedCloudDirs = append(prunedCloudDirs, oldDir)
				}
				_ = s.repo.DeleteSyncState(folder.ID, relSlash)
				res.Deleted++
			} else {
				// New file from another PC (or updated remotely after local delete) -> download to local PC
				if err := s.downloadRemoteFile(ctx, folder, relSlash, rf); err != nil {
					res.Errors++
					continue
				}
				_ = s.repo.UpsertSyncState(SyncStateEntry{
					FolderID:      folder.ID,
					RelPath:       relSlash,
					LastHash:      rf.Hash,
					LastVersionID: rf.CurrentVersionID,
				})
				res.Downloaded++
			}

		default:
			// Neither local nor remote exists anymore -> clean up stale baseline
			_ = s.repo.DeleteSyncState(folder.ID, relSlash)
		}
	}

	for _, dir := range prunedCloudDirs {
		s.filesSvc.PruneEmptyFolders(ctx, folder.DriveID, dir, rootPrefix)
	}

	_ = s.repo.UpdateLastSync(folder.ID, time.Now().UTC())
	return res, nil
}

func (s *Service) uploadLocalFile(ctx context.Context, driveID, remotePath string, lf localFileInfo) (files.FileVersion, error) {
	f, err := os.Open(lf.absPath)
	if err != nil {
		return files.FileVersion{}, err
	}
	defer f.Close()
	_, ver, err := s.filesSvc.Upload(ctx, driveID, remotePath, "", f, lf.size)
	return ver, err
}

func (s *Service) downloadRemoteFile(ctx context.Context, folder Folder, relSlash string, rf files.FileEntry) error {
	if rf.CurrentVersionID == "" {
		return errors.New("remote file has no current version")
	}
	destAbs, err := platform.SafeJoin(folder.LocalPath, relSlash)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destAbs), 0o700); err != nil {
		return err
	}
	s.watchDirectory(filepath.Dir(destAbs))

	tmp, err := os.CreateTemp(filepath.Dir(destAbs), ".teledrive-sync-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := s.filesSvc.DownloadVersion(ctx, folder.DriveID, rf.CurrentVersionID, tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destAbs); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func pruneEmptyParentDirs(dir, stopRoot string) {
	cleanRoot := filepath.Clean(stopRoot)
	cur := filepath.Clean(dir)
	for cur != cleanRoot && strings.HasPrefix(cur, cleanRoot+string(os.PathSeparator)) {
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			return
		}
		if err := os.Remove(cur); err != nil {
			return
		}
		cur = filepath.Dir(cur)
	}
}

func saveConflictCopy(srcAbs string) error {
	dir := filepath.Dir(srcAbs)
	base := filepath.Base(srcAbs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	ts := time.Now().UTC().Format("20060102-150405")
	dest := filepath.Join(dir, fmt.Sprintf("%s.conflict-%s%s", stem, ts, ext))
	for i := 1; ; i++ {
		if _, err := os.Lstat(dest); errors.Is(err, os.ErrNotExist) {
			break
		}
		dest = filepath.Join(dir, fmt.Sprintf("%s.conflict-%s-%d%s", stem, ts, i, ext))
	}
	in, err := os.Open(srcAbs)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dest)
		return err
	}
	return out.Close()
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
