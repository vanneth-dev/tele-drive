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

const dirSyncHash = "dir"

type Service struct {
	repo          *Repository
	filesSvc      *files.Service
	mu            sync.Mutex
	syncMu        sync.Mutex
	syncing       atomic.Int32
	pendingResync atomic.Bool
	watcher       *fsnotify.Watcher
	cancel        context.CancelFunc
	triggerCh     chan struct{}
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
			base := filepath.Base(ev.Name)
			if strings.HasPrefix(base, ".teledrive-sync-") || strings.HasPrefix(base, ".teledrive-restore-") || strings.HasPrefix(base, ".teledrive-rename-") {
				continue
			}
			if s.syncing.Load() > 0 {
				if ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) || ev.Has(fsnotify.Rename) || ev.Has(fsnotify.Remove) {
					s.pendingResync.Store(true)
				}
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
				interval := time.Duration(f.ScheduleIntervalSec) * time.Second
				if normalizeSyncMode(f.SyncMode) == SyncModeBidirectional && interval > 20*time.Second {
					interval = 20 * time.Second
				}
				if f.LastSyncAt != "" {
					if last, err := time.Parse(time.RFC3339Nano, f.LastSyncAt); err == nil {
						if now.Sub(last) < interval {
							continue
						}
					}
				}
				if _, err := s.SyncFolder(ctx, f.ID); err != nil {
					fmt.Fprintf(os.Stderr, "[sync] folder %s error: %v\n", f.LocalPath, err)
				}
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
		if err != nil {
			fmt.Fprintf(os.Stderr, "[sync] folder %s error: %v\n", f.LocalPath, err)
			continue
		}
		results = append(results, res)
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
	s.syncing.Add(1)
	defer func() {
		s.syncing.Add(-1)
		s.syncMu.Unlock()
		if s.pendingResync.Swap(false) {
			s.TriggerSync()
		}
	}()

	folder, err := s.repo.GetByID(folderID)
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{FolderID: folder.ID}
	rootPrefix := normalizeRemotePrefix(folder.RemotePrefix, folder.LocalPath)
	mode := normalizeSyncMode(folder.SyncMode)

	// In bidirectional mode, always pull fresh cloud state first; never sync against stale state.
	if mode == SyncModeBidirectional {
		if _, err := s.filesSvc.SyncFromRemote(ctx, folder.DriveID); err != nil {
			return res, fmt.Errorf("sync from cloud failed: %w", err)
		}
	}

	localFiles := make(map[string]localFileInfo)
	localDirs := make(map[string]string)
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
		if strings.HasPrefix(d.Name(), ".teledrive-sync-") || strings.HasPrefix(d.Name(), ".teledrive-restore-") || strings.HasPrefix(d.Name(), ".teledrive-rename-") {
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
		if _, err := platform.SafeJoin(folder.LocalPath, relSlash); err != nil {
			res.Errors++
			return nil
		}
		remotePath := path.Join(rootPrefix, relSlash)
		if _, err := platform.ValidateRelativePath(remotePath); err != nil {
			res.Errors++
			return nil
		}

		if d.IsDir() {
			localDirs[relSlash] = p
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

	// Bidirectional 3-way sync engine (PC(1) <=> Cloud <=> PC(2))
	allRemoteEntries, err := s.filesSvc.ListEntriesByPrefix(folder.DriveID, rootPrefix+"/")
	if err != nil {
		return res, err
	}
	remoteFiles := make(map[string]files.FileEntry)
	remoteDirs := make(map[string]files.FileEntry)
	prefixSlash := rootPrefix + "/"
	for _, rf := range allRemoteEntries {
		if rf.Trashed || !strings.HasPrefix(rf.FullPath, prefixSlash) {
			continue
		}
		relSlash := strings.TrimPrefix(rf.FullPath, prefixSlash)
		if relSlash == "" || isExcluded(relSlash, path.Base(relSlash), folder.Exclusions) {
			continue
		}
		if rf.IsFolder {
			remoteDirs[relSlash] = rf
		} else {
			remoteFiles[relSlash] = rf
		}
	}

	baseline, err := s.repo.ListSyncState(folder.ID)
	if err != nil {
		return res, err
	}
	baseFiles := make(map[string]SyncStateEntry)
	baseDirs := make(map[string]SyncStateEntry)
	for k, v := range baseline {
		if v.LastHash == dirSyncHash {
			baseDirs[k] = v
		} else {
			baseFiles[k] = v
		}
	}

	filePathSet := make(map[string]struct{}, len(localFiles)+len(remoteFiles)+len(baseFiles))
	for k := range localFiles {
		filePathSet[k] = struct{}{}
	}
	for k := range remoteFiles {
		filePathSet[k] = struct{}{}
	}
	for k := range baseFiles {
		filePathSet[k] = struct{}{}
	}
	allFilePaths := make([]string, 0, len(filePathSet))
	for k := range filePathSet {
		allFilePaths = append(allFilePaths, k)
	}
	sort.Strings(allFilePaths)

	handledFiles := make(map[string]bool)
	var prunedCloudDirs []string

	recordAncestorDirs := func(relSlash string) {
		cur := path.Dir(relSlash)
		for cur != "." && cur != "/" && cur != "" {
			_ = s.repo.UpsertSyncState(SyncStateEntry{
				FolderID: folder.ID,
				RelPath:  cur,
				LastHash: dirSyncHash,
			})
			baseDirs[cur] = SyncStateEntry{FolderID: folder.ID, RelPath: cur, LastHash: dirSyncHash}
			cur = path.Dir(cur)
		}
	}

	// Phase 1A: Local -> Cloud rename/move detection by content hash (zero re-upload).
	localRemovedByHash := make(map[string][]string)
	for _, relSlash := range allFilePaths {
		_, hasLocal := localFiles[relSlash]
		rf, hasRemote := remoteFiles[relSlash]
		base, hasBase := baseFiles[relSlash]
		if !hasLocal && hasRemote && hasBase && base.LastHash == rf.Hash {
			localRemovedByHash[rf.Hash] = append(localRemovedByHash[rf.Hash], relSlash)
		}
	}
	for _, relSlash := range allFilePaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		lf, hasLocal := localFiles[relSlash]
		_, hasRemote := remoteFiles[relSlash]
		_, hasBase := baseFiles[relSlash]
		if !hasLocal || hasRemote || hasBase {
			continue
		}
		cands := localRemovedByHash[lf.hash]
		if len(cands) == 0 {
			continue
		}
		oldRel := cands[0]
		localRemovedByHash[lf.hash] = cands[1:]

		oldRF := remoteFiles[oldRel]
		newRemotePath := path.Join(rootPrefix, relSlash)
		renamed, err := s.filesSvc.Rename(ctx, folder.DriveID, oldRF.ID, newRemotePath)
		if err != nil {
			continue
		}
		_ = s.repo.DeleteSyncState(folder.ID, oldRel)
		_ = s.repo.UpsertSyncState(SyncStateEntry{
			FolderID:      folder.ID,
			RelPath:       relSlash,
			LastHash:      lf.hash,
			LastVersionID: oldRF.CurrentVersionID,
		})
		recordAncestorDirs(relSlash)
		delete(remoteFiles, oldRel)
		remoteFiles[relSlash] = renamed
		handledFiles[oldRel] = true
		handledFiles[relSlash] = true
		if oldDir := path.Dir(path.Join(rootPrefix, oldRel)); oldDir != "." && oldDir != rootPrefix {
			prunedCloudDirs = append(prunedCloudDirs, oldDir)
		}
		res.Skipped++
	}

	// Phase 1B: Cloud -> Local rename/move detection by content hash (zero re-download).
	remoteRemovedByHash := make(map[string][]string)
	for _, relSlash := range allFilePaths {
		if handledFiles[relSlash] {
			continue
		}
		lf, hasLocal := localFiles[relSlash]
		_, hasRemote := remoteFiles[relSlash]
		base, hasBase := baseFiles[relSlash]
		if hasLocal && !hasRemote && hasBase && base.LastHash == lf.hash {
			remoteRemovedByHash[lf.hash] = append(remoteRemovedByHash[lf.hash], relSlash)
		}
	}
	for _, relSlash := range allFilePaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if handledFiles[relSlash] {
			continue
		}
		_, hasLocal := localFiles[relSlash]
		rf, hasRemote := remoteFiles[relSlash]
		_, hasBase := baseFiles[relSlash]
		if hasLocal || !hasRemote || hasBase {
			continue
		}
		cands := remoteRemovedByHash[rf.Hash]
		if len(cands) == 0 {
			continue
		}
		oldRel := cands[0]
		remoteRemovedByHash[rf.Hash] = cands[1:]

		oldLF := localFiles[oldRel]
		destAbs, err := platform.SafeJoin(folder.LocalPath, relSlash)
		if err != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(destAbs), 0o700); err != nil {
			continue
		}
		s.watchDirectory(filepath.Dir(destAbs))
		if err := safeLocalRename(oldLF.absPath, destAbs); err != nil {
			continue
		}
		pruneEmptyParentDirs(filepath.Dir(oldLF.absPath), folder.LocalPath)
		_ = s.repo.DeleteSyncState(folder.ID, oldRel)
		_ = s.repo.UpsertSyncState(SyncStateEntry{
			FolderID:      folder.ID,
			RelPath:       relSlash,
			LastHash:      rf.Hash,
			LastVersionID: rf.CurrentVersionID,
		})
		recordAncestorDirs(relSlash)
		delete(localFiles, oldRel)
		localFiles[relSlash] = localFileInfo{
			absPath: destAbs,
			hash:    rf.Hash,
			size:    rf.Size,
			modTime: oldLF.modTime,
		}
		handledFiles[oldRel] = true
		handledFiles[relSlash] = true
		res.Skipped++
	}

	// Phase 2: Remote file deletions -> Local (runs BEFORE downloads so case-only renames on macOS/Windows stay safe).
	for _, relSlash := range allFilePaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if handledFiles[relSlash] {
			continue
		}
		lf, hasLocal := localFiles[relSlash]
		_, hasRemote := remoteFiles[relSlash]
		base, hasBase := baseFiles[relSlash]
		if hasLocal && !hasRemote && hasBase && base.LastHash == lf.hash {
			if err := os.Remove(lf.absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				res.Errors++
				handledFiles[relSlash] = true
				continue
			}
			pruneEmptyParentDirs(filepath.Dir(lf.absPath), folder.LocalPath)
			_ = s.repo.DeleteSyncState(folder.ID, relSlash)
			delete(localFiles, relSlash)
			res.Deleted++
			handledFiles[relSlash] = true
		}
	}

	// Phase 3: Local file deletions -> Cloud Trash.
	for _, relSlash := range allFilePaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if handledFiles[relSlash] {
			continue
		}
		_, hasLocal := localFiles[relSlash]
		rf, hasRemote := remoteFiles[relSlash]
		base, hasBase := baseFiles[relSlash]
		if !hasLocal && hasRemote && hasBase && base.LastHash == rf.Hash {
			remotePath := path.Join(rootPrefix, relSlash)
			if _, err := s.filesSvc.Trash(ctx, folder.DriveID, rf.ID); err != nil {
				res.Errors++
				handledFiles[relSlash] = true
				continue
			}
			if oldDir := path.Dir(remotePath); oldDir != "." && oldDir != rootPrefix {
				prunedCloudDirs = append(prunedCloudDirs, oldDir)
			}
			_ = s.repo.DeleteSyncState(folder.ID, relSlash)
			delete(remoteFiles, relSlash)
			res.Deleted++
			handledFiles[relSlash] = true
		}
	}

	// Phase 4: Reconcile directories (deletions deepest-first, creations shallowest-first) so empty folders sync too.
	dirPathSet := make(map[string]struct{}, len(localDirs)+len(remoteDirs)+len(baseDirs))
	for k := range localDirs {
		dirPathSet[k] = struct{}{}
	}
	for k := range remoteDirs {
		dirPathSet[k] = struct{}{}
	}
	for k := range baseDirs {
		dirPathSet[k] = struct{}{}
	}
	allDirPaths := make([]string, 0, len(dirPathSet))
	for k := range dirPathSet {
		allDirPaths = append(allDirPaths, k)
	}
	// Deepest-first for safe empty-directory removal
	sort.Slice(allDirPaths, func(i, j int) bool {
		di := strings.Count(allDirPaths[i], "/")
		dj := strings.Count(allDirPaths[j], "/")
		if di != dj {
			return di > dj
		}
		return allDirPaths[i] > allDirPaths[j]
	})
	hasActiveRemoteChild := func(dirRel string) bool {
		pfx := dirRel + "/"
		for f := range remoteFiles {
			if strings.HasPrefix(f, pfx) {
				return true
			}
		}
		for d := range remoteDirs {
			if strings.HasPrefix(d, pfx) {
				return true
			}
		}
		return false
	}
	for _, relDir := range allDirPaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		absDir, hasLocalDir := localDirs[relDir]
		rd, hasRemoteDir := remoteDirs[relDir]
		_, hasBaseDir := baseDirs[relDir]

		if hasLocalDir && !hasRemoteDir && hasBaseDir {
			// Deleted remotely -> remove local directory if empty
			if entries, err := os.ReadDir(absDir); err == nil && len(entries) == 0 {
				if err := os.Remove(absDir); err == nil || errors.Is(err, os.ErrNotExist) {
					_ = s.repo.DeleteSyncState(folder.ID, relDir)
					delete(localDirs, relDir)
				}
			} else if errors.Is(err, os.ErrNotExist) {
				_ = s.repo.DeleteSyncState(folder.ID, relDir)
				delete(localDirs, relDir)
			}
		} else if !hasLocalDir && hasRemoteDir && hasBaseDir {
			// Deleted locally -> trash remote directory if it has no active children
			if !hasActiveRemoteChild(relDir) {
				if _, err := s.filesSvc.Trash(ctx, folder.DriveID, rd.ID); err == nil {
					_ = s.repo.DeleteSyncState(folder.ID, relDir)
					delete(remoteDirs, relDir)
				}
			}
		} else if !hasLocalDir && !hasRemoteDir && hasBaseDir {
			_ = s.repo.DeleteSyncState(folder.ID, relDir)
		}
	}

	// Shallowest-first for directory creation
	sort.Slice(allDirPaths, func(i, j int) bool {
		di := strings.Count(allDirPaths[i], "/")
		dj := strings.Count(allDirPaths[j], "/")
		if di != dj {
			return di < dj
		}
		return allDirPaths[i] < allDirPaths[j]
	})
	for _, relDir := range allDirPaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		_, hasLocalDir := localDirs[relDir]
		_, hasRemoteDir := remoteDirs[relDir]
		_, hasBaseDir := baseDirs[relDir]

		switch {
		case hasLocalDir && hasRemoteDir:
			_ = s.repo.UpsertSyncState(SyncStateEntry{
				FolderID: folder.ID,
				RelPath:  relDir,
				LastHash: dirSyncHash,
			})
		case hasLocalDir && !hasRemoteDir && !hasBaseDir:
			if created, err := s.filesSvc.CreateFolder(ctx, folder.DriveID, path.Join(rootPrefix, relDir)); err == nil {
				remoteDirs[relDir] = created
				_ = s.repo.UpsertSyncState(SyncStateEntry{
					FolderID: folder.ID,
					RelPath:  relDir,
					LastHash: dirSyncHash,
				})
			}
		case !hasLocalDir && hasRemoteDir && !hasBaseDir:
			if destAbs, err := platform.SafeJoin(folder.LocalPath, relDir); err == nil {
				if err := os.MkdirAll(destAbs, 0o700); err == nil {
					s.watchDirectory(destAbs)
					localDirs[relDir] = destAbs
					_ = s.repo.UpsertSyncState(SyncStateEntry{
						FolderID: folder.ID,
						RelPath:  relDir,
						LastHash: dirSyncHash,
					})
				}
			}
		}
	}

	// Phase 5: Reconcile remaining file uploads, downloads, and conflicts.
	for _, relSlash := range allFilePaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if handledFiles[relSlash] {
			continue
		}
		lf, hasLocal := localFiles[relSlash]
		rf, hasRemote := remoteFiles[relSlash]
		base, hasBase := baseFiles[relSlash]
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
				recordAncestorDirs(relSlash)
				res.Skipped++
				continue
			}

			localChanged := !hasBase || lf.hash != base.LastHash
			remoteChanged := !hasBase || rf.Hash != base.LastHash

			if localChanged && !remoteChanged {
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
				recordAncestorDirs(relSlash)
				res.Uploaded++
			} else if !localChanged && remoteChanged {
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
				recordAncestorDirs(relSlash)
				res.Downloaded++
			} else if !hasBase && !lf.modTime.Before(rf.UpdatedAt) {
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
				recordAncestorDirs(relSlash)
				res.Uploaded++
			} else {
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
				recordAncestorDirs(relSlash)
				res.Conflicts++
				res.Downloaded++
			}

		case hasLocal && !hasRemote:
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
			recordAncestorDirs(relSlash)
			res.Uploaded++

		case !hasLocal && hasRemote:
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
			recordAncestorDirs(relSlash)
			res.Downloaded++

		default:
			_ = s.repo.DeleteSyncState(folder.ID, relSlash)
		}
	}

	// Phase 6: Prune any cloud folders left empty after moves/deletes.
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

// safeLocalRename performs a 2-step rename via a temp name when only letter case differs,
// ensuring macOS (APFS) and Windows (NTFS) update the exact filename casing reliably.
func safeLocalRename(src, dst string) error {
	if strings.EqualFold(src, dst) && src != dst {
		tmp := filepath.Join(filepath.Dir(dst), fmt.Sprintf(".teledrive-rename-%s", uuid.NewString()))
		if err := os.Rename(src, tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Rename(tmp, src)
			return err
		}
		return nil
	}
	return os.Rename(src, dst)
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
