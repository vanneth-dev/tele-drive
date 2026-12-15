package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"localdrive/internal/crypto"
	"localdrive/internal/modules/drive"
	"localdrive/internal/modules/transfers"
	"localdrive/internal/platform"
	"localdrive/internal/telegram"
)

const (
	manifestPrefix   = "manifest."
	maxCaptionLength = 900
)

type Service struct {
	repo         *Repository
	driveSvc     *drive.Service
	tg           telegram.Adapter
	cryptoSvc    *crypto.Service
	transferSvc  *transfers.Service
	tempDir      string
	maxChunkSize int64
	onMutation   func(driveID string)
}

func (s *Service) SetMutationHook(fn func(driveID string)) {
	s.onMutation = fn
}

func (s *Service) notifyMutation(driveID string) {
	if s.onMutation != nil {
		s.onMutation(driveID)
	}
}

func NewService(repo *Repository, driveSvc *drive.Service, tg telegram.Adapter, cryptoSvc *crypto.Service, transferSvc *transfers.Service, tempDir string) *Service {
	svc := &Service{
		repo:        repo,
		driveSvc:    driveSvc,
		tg:          tg,
		cryptoSvc:   cryptoSvc,
		transferSvc: transferSvc,
		tempDir:     tempDir,
	}
	driveSvc.SetRebuildHook(svc.RebuildFromRemote)
	return svc
}

func (s *Service) SetChunkSizeOverride(size int64) {
	s.maxChunkSize = size
}

func (s *Service) effectiveChunkSize(d drive.Drive) int64 {
	if s.maxChunkSize > 0 {
		return s.maxChunkSize
	}
	chunk := d.ChunkSize
	if chunk <= 0 {
		chunk = telegram.DefaultChunkSize
	}
	limit := d.MaxFileSize - 4*1024*1024
	if limit > 0 && chunk > limit {
		chunk = limit
	}
	if chunk <= 0 {
		chunk = 64 * 1024 * 1024
	}
	return chunk
}

func (s *Service) List(driveID, parentPath string, trashed bool) ([]FileEntry, error) {
	if !trashed {
		clean, err := platform.ValidateFolderPath(parentPath)
		if err != nil {
			return nil, err
		}
		parentPath = clean
	}
	return s.repo.ListByParent(driveID, parentPath, trashed)
}

func (s *Service) Search(driveID, query string) ([]FileEntry, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return s.repo.ListByParent(driveID, "", false)
	}
	return s.repo.Search(driveID, query)
}

func (s *Service) GetByID(driveID, fileID string) (FileEntry, error) {
	return s.repo.GetByID(driveID, fileID)
}

func (s *Service) GetByPath(driveID, fullPath string) (FileEntry, error) {
	clean, err := platform.ValidateRelativePath(fullPath)
	if err != nil {
		return FileEntry{}, err
	}
	return s.repo.GetByPath(driveID, clean, false)
}

func (s *Service) ListByPrefix(driveID, prefix string) ([]FileEntry, error) {
	return s.repo.ListAllActiveFilesByPrefix(driveID, prefix)
}

func (s *Service) ListByPrefixIncludingTrashed(driveID, prefix string) ([]FileEntry, error) {
	return s.repo.ListAllFilesByPrefixIncludingTrashed(driveID, prefix)
}

func (s *Service) ListEntriesByPrefix(driveID, prefix string) ([]FileEntry, error) {
	return s.repo.ListAllEntriesByPrefix(driveID, prefix)
}

func (s *Service) SyncFromRemote(ctx context.Context, driveID string) (int, error) {
	d, err := s.driveSvc.GetByID(driveID)
	if err != nil {
		return 0, err
	}
	return s.RebuildFromRemote(ctx, d)
}

func (s *Service) ListVersions(driveID, fileID string) ([]FileVersion, error) {
	return s.repo.ListVersions(driveID, fileID)
}

func (s *Service) GetVersion(driveID, versionID string) (FileVersion, error) {
	return s.repo.GetVersion(driveID, versionID)
}

func (s *Service) CreateFolder(ctx context.Context, driveID, fullPath string) (FileEntry, error) {
	d, err := s.driveSvc.GetByID(driveID)
	if err != nil {
		return FileEntry{}, err
	}
	cleanPath, err := platform.ValidateRelativePath(fullPath)
	if err != nil {
		return FileEntry{}, err
	}
	if existing, err := s.repo.GetByPath(driveID, cleanPath, false); err == nil {
		if existing.IsFolder {
			return existing, nil
		}
		return FileEntry{}, ErrAlreadyExists
	}
	parent, name := splitParentName(cleanPath)
	if parent != "" {
		if err := s.ensureParentFolders(ctx, d, parent); err != nil {
			return FileEntry{}, err
		}
	}
	siblings, err := s.repo.SiblingNames(driveID, parent)
	if err != nil {
		return FileEntry{}, err
	}
	if platform.DetectCaseCollision(siblings, name) {
		return FileEntry{}, ErrCaseCollision
	}

	now := time.Now().UTC()
	entry := FileEntry{
		ID:         uuid.NewString(),
		DriveID:    driveID,
		ParentPath: parent,
		Name:       name,
		FullPath:   cleanPath,
		IsFolder:   true,
		MimeType:   "inode/directory",
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.repo.UpsertFile(entry); err != nil {
		return FileEntry{}, err
	}
	manifest := RemoteManifest{
		Schema:    1,
		Event:     "mkdir",
		FileID:    entry.ID,
		FullPath:  entry.FullPath,
		Encrypted: d.Encrypted,
		Timestamp: now,
	}
	_ = s.commitManifest(ctx, d, fmt.Sprintf("%smkdir.%s.json", manifestPrefix, entry.ID), manifest)
	s.notifyMutation(driveID)
	return entry, nil
}

func (s *Service) ensureParentFolders(ctx context.Context, d drive.Drive, parent string) error {
	parts := strings.Split(parent, "/")
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		if existing, err := s.repo.GetByPath(d.ID, cur, false); err == nil {
			if !existing.IsFolder {
				return ErrAlreadyExists
			}
			continue
		}
		p, n := splitParentName(cur)
		now := time.Now().UTC()
		folder := FileEntry{
			ID:         uuid.NewString(),
			DriveID:    d.ID,
			ParentPath: p,
			Name:       n,
			FullPath:   cur,
			IsFolder:   true,
			MimeType:   "inode/directory",
			CreatedAt:  now,
			UpdatedAt:  now,
		}
		if err := s.repo.UpsertFile(folder); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Upload(ctx context.Context, driveID, fullPath, contentType string, src io.Reader, expectedSize int64) (FileEntry, FileVersion, error) {
	d, err := s.driveSvc.GetByID(driveID)
	if err != nil {
		return FileEntry{}, FileVersion{}, err
	}
	if d.Encrypted && !d.Unlocked {
		return FileEntry{}, FileVersion{}, crypto.ErrEncryptionLocked
	}
	cleanPath, err := platform.ValidateRelativePath(fullPath)
	if err != nil {
		return FileEntry{}, FileVersion{}, err
	}
	parent, name := splitParentName(cleanPath)
	if contentType == "" {
		contentType = mime.TypeByExtension(path.Ext(name))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
	}

	existing, existsErr := s.repo.GetByPath(driveID, cleanPath, false)
	if existsErr == nil && existing.IsFolder {
		return FileEntry{}, FileVersion{}, ErrAlreadyExists
	}
	if errors.Is(existsErr, ErrFileNotFound) {
		siblings, err := s.repo.SiblingNames(driveID, parent)
		if err != nil {
			return FileEntry{}, FileVersion{}, err
		}
		if platform.DetectCaseCollision(siblings, name) {
			return FileEntry{}, FileVersion{}, ErrCaseCollision
		}
	}

	tr := s.transferSvc.Start("upload", driveID, cleanPath, expectedSize)

	chunkLimit := s.effectiveChunkSize(d)
	wholeHasher := sha256.New()
	var totalPlainSize int64
	var chunks []ChunkRef

	if err := os.MkdirAll(s.tempDir, 0o700); err != nil {
		s.transferSvc.Fail(tr.ID, err)
		return FileEntry{}, FileVersion{}, err
	}

	chunkIndex := 0
	for {
		chunkRef, readBytes, eof, err := s.processAndUploadChunk(ctx, d, src, chunkLimit, chunkIndex, wholeHasher, func(done int64) {
			s.transferSvc.Progress(tr.ID, totalPlainSize+done, expectedSize)
		})
		if err != nil {
			s.transferSvc.Fail(tr.ID, err)
			return FileEntry{}, FileVersion{}, err
		}
		if readBytes > 0 || (chunkIndex == 0 && eof) {
			chunks = append(chunks, chunkRef)
			totalPlainSize += readBytes
			chunkIndex++
		}
		if eof {
			break
		}
	}

	wholeHash := hex.EncodeToString(wholeHasher.Sum(nil))

	if existsErr == nil && existing.Hash == wholeHash && existing.Size == totalPlainSize && existing.CurrentVersionID != "" {
		ver, vErr := s.repo.GetVersion(driveID, existing.CurrentVersionID)
		if vErr == nil {
			s.transferSvc.Complete(tr.ID, totalPlainSize)
			return existing, ver, nil
		}
	}

	if parent != "" {
		if err := s.ensureParentFolders(ctx, d, parent); err != nil {
			s.transferSvc.Fail(tr.ID, err)
			return FileEntry{}, FileVersion{}, err
		}
	}

	now := time.Now().UTC()
	var fileID string
	var createdAt time.Time
	if existsErr == nil {
		fileID = existing.ID
		createdAt = existing.CreatedAt
	} else {
		fileID = uuid.NewString()
		createdAt = now
	}

	verNum, err := s.repo.NextVersionNum(driveID, fileID)
	if err != nil {
		s.transferSvc.Fail(tr.ID, err)
		return FileEntry{}, FileVersion{}, err
	}

	versionID := uuid.NewString()
	shortHash := wholeHash
	if len(shortHash) > 12 {
		shortHash = shortHash[:12]
	}
	manifestKey := fmt.Sprintf("%s%s.%d.%s.json", manifestPrefix, fileID, verNum, shortHash)

	manifest := RemoteManifest{
		Schema:     1,
		Event:      "upload",
		FileID:     fileID,
		VersionID:  versionID,
		VersionNum: verNum,
		FullPath:   cleanPath,
		MimeType:   contentType,
		Size:       totalPlainSize,
		Hash:       wholeHash,
		Encrypted:  d.Encrypted,
		Chunks:     chunks,
		Timestamp:  now,
	}

	if err := s.commitManifest(ctx, d, manifestKey, manifest); err != nil {
		s.transferSvc.Fail(tr.ID, err)
		return FileEntry{}, FileVersion{}, err
	}

	version := FileVersion{
		ID:                versionID,
		FileID:            fileID,
		DriveID:           driveID,
		VersionNum:        verNum,
		Size:              totalPlainSize,
		Hash:              wholeHash,
		Encrypted:         d.Encrypted,
		Chunks:            chunks,
		RemoteManifestKey: manifestKey,
		CreatedAt:         now,
	}

	entry := FileEntry{
		ID:               fileID,
		DriveID:          driveID,
		ParentPath:       parent,
		Name:             name,
		FullPath:         cleanPath,
		IsFolder:         false,
		Size:             totalPlainSize,
		Hash:             wholeHash,
		MimeType:         contentType,
		CurrentVersionID: versionID,
		Trashed:          false,
		CreatedAt:        createdAt,
		UpdatedAt:        now,
	}

	if err := s.repo.UpsertFile(entry); err != nil {
		s.transferSvc.Fail(tr.ID, err)
		return FileEntry{}, FileVersion{}, err
	}
	if err := s.repo.InsertVersion(version); err != nil {
		s.transferSvc.Fail(tr.ID, err)
		return FileEntry{}, FileVersion{}, err
	}

	s.transferSvc.Complete(tr.ID, totalPlainSize)
	s.notifyMutation(driveID)
	return entry, version, nil
}

func (s *Service) processAndUploadChunk(ctx context.Context, d drive.Drive, src io.Reader, limit int64, index int, wholeHasher io.Writer, onProgress func(int64)) (ChunkRef, int64, bool, error) {
	tmpPlain, err := os.CreateTemp(s.tempDir, "chunk-plain-*")
	if err != nil {
		return ChunkRef{}, 0, false, err
	}
	plainPath := tmpPlain.Name()
	defer os.Remove(plainPath)

	chunkHasher := sha256.New()
	limited := io.LimitReader(src, limit)
	written, err := io.Copy(io.MultiWriter(tmpPlain, chunkHasher, wholeHasher), limited)
	closeErr := tmpPlain.Close()
	if err != nil {
		return ChunkRef{}, 0, false, err
	}
	if closeErr != nil {
		return ChunkRef{}, 0, false, closeErr
	}

	eof := written < limit
	if written == 0 && index > 0 {
		return ChunkRef{}, 0, true, nil
	}

	chunkHash := hex.EncodeToString(chunkHasher.Sum(nil))
	if existing, found, err := s.repo.FindChunk(d.ID, chunkHash, d.Encrypted); err == nil && found {
		existing.Index = index
		existing.PlainSize = written
		if onProgress != nil {
			onProgress(written)
		}
		return existing, written, eof, nil
	}

	uploadPath := plainPath
	wireSize := written
	encTag := "p"
	if d.Encrypted {
		encTag = "e"
		tmpEnc, err := os.CreateTemp(s.tempDir, "chunk-enc-*")
		if err != nil {
			return ChunkRef{}, 0, false, err
		}
		encPath := tmpEnc.Name()
		defer os.Remove(encPath)

		inFile, err := os.Open(plainPath)
		if err != nil {
			tmpEnc.Close()
			return ChunkRef{}, 0, false, err
		}
		encWriter, err := s.cryptoSvc.EncryptStream(d.ChannelID, tmpEnc)
		if err != nil {
			inFile.Close()
			tmpEnc.Close()
			return ChunkRef{}, 0, false, err
		}
		_, copyErr := io.Copy(encWriter, inFile)
		encCloseErr := encWriter.Close()
		inFile.Close()
		info, statErr := tmpEnc.Stat()
		tmpEnc.Close()
		if copyErr != nil {
			return ChunkRef{}, 0, false, copyErr
		}
		if encCloseErr != nil {
			return ChunkRef{}, 0, false, encCloseErr
		}
		if statErr != nil {
			return ChunkRef{}, 0, false, statErr
		}
		uploadPath = encPath
		wireSize = info.Size()
	}

	objectKey := fmt.Sprintf("chunk.%s.%s", encTag, chunkHash)
	f, err := os.Open(uploadPath)
	if err != nil {
		return ChunkRef{}, 0, false, err
	}
	defer f.Close()

	msg, err := s.tg.UploadObject(ctx, d.ChannelID, objectKey, "", f, wireSize, onProgress)
	if err != nil {
		return ChunkRef{}, 0, false, err
	}

	ref := ChunkRef{
		Index:     index,
		Hash:      chunkHash,
		ObjectKey: objectKey,
		PlainSize: written,
		WireSize:  wireSize,
		Encrypted: d.Encrypted,
		MessageID: msg.MessageID,
	}
	_ = s.repo.SaveChunk(d.ID, ref)
	return ref, written, eof, nil
}

func (s *Service) commitManifest(ctx context.Context, d drive.Drive, objectKey string, manifest RemoteManifest) error {
	raw, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	var payload []byte
	var caption string
	if d.Encrypted {
		encStr, err := s.cryptoSvc.EncryptMetadata(d.ChannelID, raw)
		if err != nil {
			return err
		}
		payload = []byte(encStr)
		if len(encStr) <= maxCaptionLength {
			caption = encStr
		} else {
			caption = "age1:body"
		}
	} else {
		plainStr := "plain:" + string(raw)
		payload = []byte(plainStr)
		if len(plainStr) <= maxCaptionLength {
			caption = plainStr
		} else {
			caption = "plain:body"
		}
	}
	_, err = s.tg.UploadObject(ctx, d.ChannelID, objectKey, caption, bytes.NewReader(payload), int64(len(payload)), nil)
	return err
}

func (s *Service) DownloadVersion(ctx context.Context, driveID, versionID string, dst io.Writer) (FileVersion, error) {
	v, err := s.repo.GetVersion(driveID, versionID)
	if err != nil {
		return FileVersion{}, err
	}
	if err := s.DownloadVersionRange(ctx, driveID, versionID, 0, v.Size-1, dst); err != nil {
		return FileVersion{}, err
	}
	return v, nil
}

func (s *Service) DownloadVersionRange(ctx context.Context, driveID, versionID string, start, end int64, dst io.Writer) error {
	d, err := s.driveSvc.GetByID(driveID)
	if err != nil {
		return err
	}
	v, err := s.repo.GetVersion(driveID, versionID)
	if err != nil {
		return err
	}
	if v.Encrypted && !d.Unlocked {
		return crypto.ErrEncryptionLocked
	}
	if v.Size == 0 {
		return nil
	}
	if start < 0 {
		start = 0
	}
	if end < 0 || end >= v.Size {
		end = v.Size - 1
	}
	if start > end {
		return errors.New("invalid byte range")
	}

	tr := s.transferSvc.Start("download", driveID, versionID, end-start+1)
	var writtenTotal int64
	var offset int64

	for _, ch := range v.Chunks {
		chunkStart := offset
		chunkEnd := offset + ch.PlainSize - 1
		offset += ch.PlainSize

		if chunkEnd < start {
			continue
		}
		if chunkStart > end {
			break
		}

		skipInChunk := int64(0)
		if start > chunkStart {
			skipInChunk = start - chunkStart
		}
		takeEndInChunk := ch.PlainSize - 1
		if end < chunkEnd {
			takeEndInChunk = end - chunkStart
		}
		takeLen := takeEndInChunk - skipInChunk + 1

		if err := s.streamChunkSlice(ctx, d, ch, skipInChunk, takeLen, dst, func(n int64) {
			s.transferSvc.Progress(tr.ID, writtenTotal+n, end-start+1)
		}); err != nil {
			s.transferSvc.Fail(tr.ID, err)
			return err
		}
		writtenTotal += takeLen
	}

	s.transferSvc.Complete(tr.ID, writtenTotal)
	return nil
}

func (s *Service) streamChunkSlice(ctx context.Context, d drive.Drive, ch ChunkRef, skip, length int64, dst io.Writer, onProgress func(int64)) error {
	if err := os.MkdirAll(s.tempDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.tempDir, "dl-chunk-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := s.tg.DownloadObject(ctx, d.ChannelID, ch.ObjectKey, tmp, nil); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		tmp.Close()
		return err
	}
	defer tmp.Close()

	var reader io.Reader = tmp
	if ch.Encrypted {
		dec, err := s.cryptoSvc.DecryptStream(d.ChannelID, tmp)
		if err != nil {
			return err
		}
		reader = dec
	}

	if skip > 0 {
		if _, err := io.CopyN(io.Discard, reader, skip); err != nil {
			return err
		}
	}
	if length > 0 {
		n, err := io.CopyN(dst, reader, length)
		if err != nil {
			return err
		}
		if onProgress != nil {
			onProgress(n)
		}
	}
	return nil
}

func (s *Service) Rename(ctx context.Context, driveID, fileID, newPath string) (FileEntry, error) {
	d, err := s.driveSvc.GetByID(driveID)
	if err != nil {
		return FileEntry{}, err
	}
	entry, err := s.repo.GetByID(driveID, fileID)
	if err != nil {
		return FileEntry{}, err
	}
	cleanNew, err := platform.ValidateRelativePath(newPath)
	if err != nil {
		return FileEntry{}, err
	}
	if cleanNew == entry.FullPath {
		return entry, nil
	}
	if entry.IsFolder && strings.HasPrefix(cleanNew, entry.FullPath+"/") {
		return FileEntry{}, errors.New("cannot move a folder into itself")
	}
	if _, err := s.repo.GetByPath(driveID, cleanNew, false); err == nil {
		return FileEntry{}, ErrAlreadyExists
	}
	parent, name := splitParentName(cleanNew)
	siblings, err := s.repo.SiblingNamesExcluding(driveID, parent, entry.ID)
	if err != nil {
		return FileEntry{}, err
	}
	if platform.DetectCaseCollision(siblings, name) {
		return FileEntry{}, ErrCaseCollision
	}
	if parent != "" {
		if err := s.ensureParentFolders(ctx, d, parent); err != nil {
			return FileEntry{}, err
		}
	}

	oldFullPath := entry.FullPath
	now := time.Now().UTC()
	entry.ParentPath = parent
	entry.Name = name
	entry.FullPath = cleanNew
	entry.UpdatedAt = now
	if err := s.repo.UpsertFile(entry); err != nil {
		return FileEntry{}, err
	}

	manifest := RemoteManifest{
		Schema:    1,
		Event:     "rename",
		FileID:    entry.ID,
		OldPath:   oldFullPath,
		FullPath:  entry.FullPath,
		Encrypted: d.Encrypted,
		Timestamp: now,
	}
	_ = s.commitManifest(ctx, d, fmt.Sprintf("%srename.%s.%d.json", manifestPrefix, entry.ID, now.UnixNano()), manifest)

	if entry.IsFolder {
		oldPrefix := oldFullPath + "/"
		if descendants, err := s.repo.ListAllEntriesByPrefix(driveID, oldPrefix); err == nil {
			for _, child := range descendants {
				if child.Trashed {
					continue
				}
				childOldPath := child.FullPath
				relSuffix := strings.TrimPrefix(child.FullPath, oldPrefix)
				newChildPath := cleanNew + "/" + relSuffix
				childParent, childName := splitParentName(newChildPath)
				child.ParentPath = childParent
				child.Name = childName
				child.FullPath = newChildPath
				child.UpdatedAt = now
				if err := s.repo.UpsertFile(child); err == nil {
					childManifest := RemoteManifest{
						Schema:    1,
						Event:     "rename",
						FileID:    child.ID,
						OldPath:   childOldPath,
						FullPath:  child.FullPath,
						Encrypted: d.Encrypted,
						Timestamp: now,
					}
					_ = s.commitManifest(ctx, d, fmt.Sprintf("%srename.%s.%d.json", manifestPrefix, child.ID, now.UnixNano()), childManifest)
				}
			}
		}
	}
	s.notifyMutation(driveID)
	return entry, nil
}

// PruneEmptyFolders trashes empty cloud folders starting from dirPath up to (but not including) stopRoot.
func (s *Service) PruneEmptyFolders(ctx context.Context, driveID, dirPath, stopRoot string) {
	cleanRoot := strings.Trim(stopRoot, "/")
	cur := strings.Trim(dirPath, "/")
	for cur != "" && cur != cleanRoot && strings.HasPrefix(cur, cleanRoot+"/") {
		folderEntry, err := s.repo.GetByPath(driveID, cur, false)
		if err != nil || !folderEntry.IsFolder {
			return
		}
		descendants, err := s.repo.ListAllEntriesByPrefix(driveID, cur+"/")
		if err != nil {
			return
		}
		hasActiveChild := false
		for _, child := range descendants {
			if !child.Trashed {
				hasActiveChild = true
				break
			}
		}
		if hasActiveChild {
			return
		}
		if _, err := s.Trash(ctx, driveID, folderEntry.ID); err != nil {
			return
		}
		parent, _ := splitParentName(cur)
		cur = parent
	}
}

func (s *Service) Trash(ctx context.Context, driveID, fileID string) (FileEntry, error) {
	d, err := s.driveSvc.GetByID(driveID)
	if err != nil {
		return FileEntry{}, err
	}
	entry, err := s.repo.GetByID(driveID, fileID)
	if err != nil {
		return FileEntry{}, err
	}
	now := time.Now().UTC()
	entry.Trashed = true
	entry.TrashedAt = now.Format(time.RFC3339Nano)
	entry.UpdatedAt = now
	if err := s.repo.UpsertFile(entry); err != nil {
		return FileEntry{}, err
	}
	manifest := RemoteManifest{
		Schema:    1,
		Event:     "trash",
		FileID:    entry.ID,
		FullPath:  entry.FullPath,
		Encrypted: d.Encrypted,
		Timestamp: now,
	}
	_ = s.commitManifest(ctx, d, fmt.Sprintf("%strash.%s.%d.json", manifestPrefix, entry.ID, now.UnixNano()), manifest)

	if entry.IsFolder {
		if descendants, err := s.repo.ListAllEntriesByPrefix(driveID, entry.FullPath+"/"); err == nil {
			for _, child := range descendants {
				if child.Trashed {
					continue
				}
				child.Trashed = true
				child.TrashedAt = entry.TrashedAt
				child.UpdatedAt = now
				if err := s.repo.UpsertFile(child); err == nil {
					childManifest := RemoteManifest{
						Schema:    1,
						Event:     "trash",
						FileID:    child.ID,
						FullPath:  child.FullPath,
						Encrypted: d.Encrypted,
						Timestamp: now,
					}
					_ = s.commitManifest(ctx, d, fmt.Sprintf("%strash.%s.%d.json", manifestPrefix, child.ID, now.UnixNano()), childManifest)
				}
			}
		}
	}
	s.notifyMutation(driveID)
	return entry, nil
}

func (s *Service) RestoreFromTrash(ctx context.Context, driveID, fileID string) (FileEntry, error) {
	d, err := s.driveSvc.GetByID(driveID)
	if err != nil {
		return FileEntry{}, err
	}
	entry, err := s.repo.GetByID(driveID, fileID)
	if err != nil {
		return FileEntry{}, err
	}
	if _, err := s.repo.GetByPath(driveID, entry.FullPath, false); err == nil {
		return FileEntry{}, ErrAlreadyExists
	}
	now := time.Now().UTC()
	entry.Trashed = false
	entry.TrashedAt = ""
	entry.UpdatedAt = now
	if err := s.repo.UpsertFile(entry); err != nil {
		return FileEntry{}, err
	}
	manifest := RemoteManifest{
		Schema:    1,
		Event:     "restore",
		FileID:    entry.ID,
		FullPath:  entry.FullPath,
		Encrypted: d.Encrypted,
		Timestamp: now,
	}
	_ = s.commitManifest(ctx, d, fmt.Sprintf("%srestore.%s.%d.json", manifestPrefix, entry.ID, now.UnixNano()), manifest)

	if entry.IsFolder {
		if descendants, err := s.repo.ListAllEntriesByPrefix(driveID, entry.FullPath+"/"); err == nil {
			for _, child := range descendants {
				if !child.Trashed {
					continue
				}
				if _, conflict := s.repo.GetByPath(driveID, child.FullPath, false); conflict == nil {
					continue
				}
				child.Trashed = false
				child.TrashedAt = ""
				child.UpdatedAt = now
				if err := s.repo.UpsertFile(child); err == nil {
					childManifest := RemoteManifest{
						Schema:    1,
						Event:     "restore",
						FileID:    child.ID,
						FullPath:  child.FullPath,
						Encrypted: d.Encrypted,
						Timestamp: now,
					}
					_ = s.commitManifest(ctx, d, fmt.Sprintf("%srestore.%s.%d.json", manifestPrefix, child.ID, now.UnixNano()), childManifest)
				}
			}
		}
	}
	s.notifyMutation(driveID)
	return entry, nil
}

func (s *Service) PermanentDelete(ctx context.Context, driveID, fileID string) error {
	d, err := s.driveSvc.GetByID(driveID)
	if err != nil {
		return err
	}
	entry, err := s.repo.GetByID(driveID, fileID)
	if err != nil {
		return err
	}
	if entry.IsFolder {
		if descendants, err := s.repo.ListAllEntriesByPrefix(driveID, entry.FullPath+"/"); err == nil {
			for _, child := range descendants {
				if !child.IsFolder {
					_ = s.permanentDeleteSingle(ctx, d, child)
				}
			}
			for _, child := range descendants {
				if child.IsFolder {
					_ = s.permanentDeleteSingle(ctx, d, child)
				}
			}
		}
	}
	return s.permanentDeleteSingle(ctx, d, entry)
}

func (s *Service) permanentDeleteSingle(ctx context.Context, d drive.Drive, entry FileEntry) error {
	versions, err := s.repo.ListVersions(d.ID, entry.ID)
	if err != nil {
		return err
	}
	stillUsed, err := s.repo.ReferencedChunkKeys(d.ID, entry.ID)
	if err != nil {
		return err
	}

	keysToDelete := make([]string, 0)
	orphanChunks := make([]string, 0)
	seen := make(map[string]bool)
	addKey := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			keysToDelete = append(keysToDelete, k)
		}
	}

	for _, v := range versions {
		addKey(v.RemoteManifestKey)
		for _, ch := range v.Chunks {
			if !stillUsed[ch.ObjectKey] {
				addKey(ch.ObjectKey)
				orphanChunks = append(orphanChunks, ch.ObjectKey)
			}
		}
	}

	if remoteManifests, err := s.tg.ListObjects(ctx, d.ChannelID, manifestPrefix); err == nil {
		for _, rm := range remoteManifests {
			if m, err := s.decodeManifest(ctx, d, rm); err == nil {
				if m.FileID == entry.ID || m.FullPath == entry.FullPath {
					addKey(rm.ObjectKey)
				}
			}
		}
	}

	if err := s.tg.DeleteObjects(ctx, d.ChannelID, keysToDelete); err != nil {
		return err
	}
	if err := s.repo.HardDeleteFile(d.ID, entry.ID, orphanChunks); err != nil {
		return err
	}
	s.notifyMutation(d.ID)
	return nil
}

func (s *Service) RebuildFromRemote(ctx context.Context, d drive.Drive) (int, error) {
	msgs, err := s.tg.ListObjects(ctx, d.ChannelID, manifestPrefix)
	if err != nil {
		return 0, err
	}

	type decodedItem struct {
		msg      telegram.RemoteMessage
		manifest RemoteManifest
	}
	decoded := make([]decodedItem, 0, len(msgs))
	for _, msg := range msgs {
		manifest, err := s.decodeManifest(ctx, d, msg)
		if err != nil {
			return 0, err
		}
		decoded = append(decoded, decodedItem{msg: msg, manifest: manifest})
	}

	if err := s.repo.DeleteDriveFiles(d.ID); err != nil {
		return 0, err
	}

	rebuilt := 0
	fileIDAlias := make(map[string]string)
	resolveID := func(id string) string {
		if mapped, ok := fileIDAlias[id]; ok {
			return mapped
		}
		return id
	}

	for _, item := range decoded {
		msg := item.msg
		manifest := item.manifest
		switch manifest.Event {
		case "mkdir":
			clean, err := platform.ValidateRelativePath(manifest.FullPath)
			if err != nil {
				continue
			}
			if existing, err := s.repo.GetByPath(d.ID, clean, false); err == nil {
				fileIDAlias[manifest.FileID] = existing.ID
				continue
			}
			parent, name := splitParentName(clean)
			if parent != "" {
				_ = s.ensureParentFolders(ctx, d, parent)
			}
			_ = s.repo.UpsertFile(FileEntry{
				ID:         manifest.FileID,
				DriveID:    d.ID,
				ParentPath: parent,
				Name:       name,
				FullPath:   clean,
				IsFolder:   true,
				MimeType:   "inode/directory",
				CreatedAt:  manifest.Timestamp,
				UpdatedAt:  manifest.Timestamp,
			})
		case "upload":
			clean, err := platform.ValidateRelativePath(manifest.FullPath)
			if err != nil {
				continue
			}
			parent, name := splitParentName(clean)
			if parent != "" {
				_ = s.ensureParentFolders(ctx, d, parent)
			}
			targetFileID := resolveID(manifest.FileID)
			createdAt := manifest.Timestamp
			verNum := manifest.VersionNum
			if existing, err := s.repo.GetByID(d.ID, targetFileID); err == nil {
				createdAt = existing.CreatedAt
			} else if byPath, err := s.repo.GetByPath(d.ID, clean, false); err == nil && !byPath.IsFolder {
				targetFileID = byPath.ID
				fileIDAlias[manifest.FileID] = byPath.ID
				createdAt = byPath.CreatedAt
				if nextNum, nErr := s.repo.NextVersionNum(d.ID, targetFileID); nErr == nil && nextNum > verNum {
					verNum = nextNum
				}
			}
			entry := FileEntry{
				ID:               targetFileID,
				DriveID:          d.ID,
				ParentPath:       parent,
				Name:             name,
				FullPath:         clean,
				IsFolder:         false,
				Size:             manifest.Size,
				Hash:             manifest.Hash,
				MimeType:         manifest.MimeType,
				CurrentVersionID: manifest.VersionID,
				Trashed:          false,
				CreatedAt:        createdAt,
				UpdatedAt:        manifest.Timestamp,
			}
			if err := s.repo.UpsertFile(entry); err != nil {
				return rebuilt, err
			}
			ver := FileVersion{
				ID:                manifest.VersionID,
				FileID:            targetFileID,
				DriveID:           d.ID,
				VersionNum:        verNum,
				Size:              manifest.Size,
				Hash:              manifest.Hash,
				Encrypted:         manifest.Encrypted,
				Chunks:            manifest.Chunks,
				RemoteManifestKey: msg.ObjectKey,
				CreatedAt:         manifest.Timestamp,
			}
			if err := s.repo.InsertVersion(ver); err != nil {
				return rebuilt, err
			}
			for _, ch := range manifest.Chunks {
				_ = s.repo.SaveChunk(d.ID, ch)
			}
			rebuilt++
		case "rename":
			existing, err := s.repo.GetByID(d.ID, resolveID(manifest.FileID))
			if err != nil && manifest.OldPath != "" {
				if oldClean, pErr := platform.ValidateRelativePath(manifest.OldPath); pErr == nil {
					existing, err = s.repo.GetByPath(d.ID, oldClean, false)
					if err == nil {
						fileIDAlias[manifest.FileID] = existing.ID
					}
				}
			}
			if err == nil {
				if clean, err := platform.ValidateRelativePath(manifest.FullPath); err == nil {
					if conflictEntry, conflict := s.repo.GetByPath(d.ID, clean, false); conflict != nil || conflictEntry.ID == existing.ID {
						oldFullPath := existing.FullPath
						p, n := splitParentName(clean)
						if p != "" {
							_ = s.ensureParentFolders(ctx, d, p)
						}
						existing.ParentPath = p
						existing.Name = n
						existing.FullPath = clean
						existing.UpdatedAt = manifest.Timestamp
						_ = s.repo.UpsertFile(existing)
						if existing.IsFolder && oldFullPath != clean {
							oldPrefix := oldFullPath + "/"
							if descendants, dErr := s.repo.ListAllEntriesByPrefix(d.ID, oldPrefix); dErr == nil {
								for _, child := range descendants {
									if child.Trashed {
										continue
									}
									relSuffix := strings.TrimPrefix(child.FullPath, oldPrefix)
									newChildPath := clean + "/" + relSuffix
									cp, cn := splitParentName(newChildPath)
									child.ParentPath = cp
									child.Name = cn
									child.FullPath = newChildPath
									child.UpdatedAt = manifest.Timestamp
									_ = s.repo.UpsertFile(child)
								}
							}
						}
					}
				}
			}
		case "trash":
			existing, err := s.repo.GetByID(d.ID, resolveID(manifest.FileID))
			if err != nil && manifest.FullPath != "" {
				if clean, pErr := platform.ValidateRelativePath(manifest.FullPath); pErr == nil {
					existing, err = s.repo.GetByPath(d.ID, clean, false)
				}
			}
			if err == nil {
				existing.Trashed = true
				existing.TrashedAt = manifest.Timestamp.Format(time.RFC3339Nano)
				existing.UpdatedAt = manifest.Timestamp
				_ = s.repo.UpsertFile(existing)
				if existing.IsFolder {
					if descendants, dErr := s.repo.ListAllEntriesByPrefix(d.ID, existing.FullPath+"/"); dErr == nil {
						for _, child := range descendants {
							if !child.Trashed {
								child.Trashed = true
								child.TrashedAt = existing.TrashedAt
								child.UpdatedAt = manifest.Timestamp
								_ = s.repo.UpsertFile(child)
							}
						}
					}
				}
			}
		case "restore":
			if existing, err := s.repo.GetByID(d.ID, resolveID(manifest.FileID)); err == nil {
				if _, conflict := s.repo.GetByPath(d.ID, existing.FullPath, false); conflict != nil {
					existing.Trashed = false
					existing.TrashedAt = ""
					existing.UpdatedAt = manifest.Timestamp
					_ = s.repo.UpsertFile(existing)
					if existing.IsFolder {
						if descendants, dErr := s.repo.ListAllEntriesByPrefix(d.ID, existing.FullPath+"/"); dErr == nil {
							for _, child := range descendants {
								if child.Trashed {
									if _, cConflict := s.repo.GetByPath(d.ID, child.FullPath, false); cConflict != nil {
										child.Trashed = false
										child.TrashedAt = ""
										child.UpdatedAt = manifest.Timestamp
										_ = s.repo.UpsertFile(child)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	return rebuilt, nil
}

func (s *Service) decodeManifest(ctx context.Context, d drive.Drive, msg telegram.RemoteMessage) (RemoteManifest, error) {
	tryDecode := func(rawText string) (RemoteManifest, error) {
		if rawText == "" || rawText == "age1:body" || rawText == "plain:body" {
			return RemoteManifest{}, errors.New("manifest stored in body")
		}
		var plain []byte
		var err error
		if strings.HasPrefix(rawText, "age1:") {
			plain, err = s.cryptoSvc.DecryptMetadata(d.ChannelID, rawText)
			if err != nil {
				return RemoteManifest{}, err
			}
		} else if strings.HasPrefix(rawText, "plain:") {
			plain = []byte(strings.TrimPrefix(rawText, "plain:"))
		} else {
			plain = []byte(rawText)
		}
		var m RemoteManifest
		if err := json.Unmarshal(plain, &m); err != nil {
			return RemoteManifest{}, err
		}
		return m, nil
	}

	if m, err := tryDecode(msg.Caption); err == nil {
		return m, nil
	}

	var buf bytes.Buffer
	if err := s.tg.DownloadObject(ctx, d.ChannelID, msg.ObjectKey, &buf, nil); err != nil {
		return RemoteManifest{}, err
	}
	return tryDecode(buf.String())
}

func splitParentName(cleanPath string) (string, string) {
	dir := path.Dir(cleanPath)
	if dir == "." || dir == "/" {
		return "", cleanPath
	}
	return dir, path.Base(cleanPath)
}
