package s3

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"localdrive/internal/middleware"
	"localdrive/internal/modules/drive"
	"localdrive/internal/modules/files"
	"localdrive/internal/platform"
)

const (
	s3SecretKeyPrefix = "s3-secret:"
	s3ConfigEnabled   = "s3_enabled"
)

type Service struct {
	repo      *Repository
	driveSvc  *drive.Service
	filesSvc  *files.Service
	keyring   platform.Keyring
	tempDir   string
	port      int
	mu        sync.Mutex
	server    *http.Server
	running   bool
	boundAddr string
}

func NewService(repo *Repository, driveSvc *drive.Service, filesSvc *files.Service, kr platform.Keyring, tempDir string, port int) *Service {
	if kr == nil {
		kr = platform.OSKeyring{}
	}
	if port <= 0 {
		port = 9000
	}
	return &Service{
		repo:      repo,
		driveSvc:  driveSvc,
		filesSvc:  filesSvc,
		keyring:   kr,
		tempDir:   tempDir,
		port:      port,
		boundAddr: fmt.Sprintf("127.0.0.1:%d", port),
	}
}

func (s *Service) CreateKey(label string) (CreatedAccessKey, error) {
	accessKeyID := "TDK" + strings.ToUpper(randomHex(10))
	secretKey := randomHex(20)
	if err := s.keyring.Set(platform.KeyringService, s3SecretKeyPrefix+accessKeyID, secretKey); err != nil {
		return CreatedAccessKey{}, err
	}
	k := AccessKey{
		AccessKeyID: accessKeyID,
		Label:       strings.TrimSpace(label),
		CreatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := s.repo.CreateKey(k); err != nil {
		_ = s.keyring.Delete(platform.KeyringService, s3SecretKeyPrefix+accessKeyID)
		return CreatedAccessKey{}, err
	}
	return CreatedAccessKey{AccessKey: k, SecretAccessKey: secretKey}, nil
}

func (s *Service) ListKeys() ([]AccessKey, error) {
	return s.repo.ListKeys()
}

func (s *Service) RevokeKey(accessKeyID string) error {
	if err := s.repo.RevokeKey(accessKeyID); err != nil {
		return err
	}
	_ = s.keyring.Delete(platform.KeyringService, s3SecretKeyPrefix+accessKeyID)
	return nil
}

func (s *Service) LookupSecret(accessKeyID string) (string, error) {
	if _, err := s.repo.GetActiveKey(accessKeyID); err != nil {
		return "", err
	}
	return s.keyring.Get(platform.KeyringService, s3SecretKeyPrefix+accessKeyID)
}

func (s *Service) Status() Status {
	enabledVal, _ := s.driveSvc.GetConfig(s3ConfigEnabled)
	s.mu.Lock()
	running := s.running
	addr := s.boundAddr
	s.mu.Unlock()
	return Status{
		Enabled:  enabledVal == "true" || running,
		Running:  running,
		Endpoint: "http://" + addr,
		Region:   "us-east-1",
	}
}

func (s *Service) NewGatewayRouter() *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(middleware.S3SigV4(s.LookupSecret))
	ctrl := NewController(s)
	RegisterS3GatewayRoutes(r, ctrl)
	return r
}

func (s *Service) StartGateway() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	addr := fmt.Sprintf("127.0.0.1:%d", s.port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           s.NewGatewayRouter(),
		ReadHeaderTimeout: 30 * time.Second,
	}
	s.server = srv
	s.running = true
	s.boundAddr = ln.Addr().String()
	_ = s.driveSvc.SetConfig(s3ConfigEnabled, "true")
	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

func (s *Service) StopGateway(ctx context.Context) error {
	s.mu.Lock()
	srv := s.server
	s.server = nil
	s.running = false
	s.mu.Unlock()
	_ = s.driveSvc.SetConfig(s3ConfigEnabled, "false")
	if srv != nil {
		return srv.Shutdown(ctx)
	}
	return nil
}

func (s *Service) StartIfEnabled() error {
	val, _ := s.driveSvc.GetConfig(s3ConfigEnabled)
	if val == "true" {
		return s.StartGateway()
	}
	return nil
}

func (s *Service) ListBuckets() ([]drive.Drive, error) {
	return s.driveSvc.List()
}

func (s *Service) CreateBucket(ctx context.Context, name string) (drive.Drive, error) {
	return s.driveSvc.CreateBucketDrive(ctx, name)
}

func (s *Service) GetBucket(name string) (drive.Drive, error) {
	return s.driveSvc.GetByName(name)
}

func (s *Service) ListObjectsV2(bucketName, prefix, delimiter, continuationToken string, maxKeys int) (xmlListObjectsV2Result, error) {
	d, err := s.driveSvc.GetByName(bucketName)
	if err != nil {
		return xmlListObjectsV2Result{}, err
	}
	if maxKeys <= 0 || maxKeys > 1000 {
		maxKeys = 1000
	}
	all, err := s.filesSvc.ListByPrefix(d.ID, prefix)
	if err != nil {
		return xmlListObjectsV2Result{}, err
	}

	var filtered []files.FileEntry
	commonPrefixSet := make(map[string]struct{})
	for _, f := range all {
		if continuationToken != "" && f.FullPath <= continuationToken {
			continue
		}
		if delimiter != "" {
			rest := strings.TrimPrefix(f.FullPath, prefix)
			if idx := strings.Index(rest, delimiter); idx >= 0 {
				cp := prefix + rest[:idx+len(delimiter)]
				commonPrefixSet[cp] = struct{}{}
				continue
			}
		}
		filtered = append(filtered, f)
	}

	isTruncated := false
	nextToken := ""
	if len(filtered) > maxKeys {
		isTruncated = true
		filtered = filtered[:maxKeys]
		nextToken = filtered[len(filtered)-1].FullPath
	}

	contents := make([]xmlObject, 0, len(filtered))
	for _, f := range filtered {
		contents = append(contents, xmlObject{
			Key:          f.FullPath,
			LastModified: f.UpdatedAt.UTC().Format(time.RFC3339),
			ETag:         fmt.Sprintf(`"%s"`, f.Hash),
			Size:         f.Size,
			StorageClass: "STANDARD",
		})
	}

	var commonPrefixes []xmlCommonPrefix
	for cp := range commonPrefixSet {
		commonPrefixes = append(commonPrefixes, xmlCommonPrefix{Prefix: cp})
	}
	sort.Slice(commonPrefixes, func(i, j int) bool { return commonPrefixes[i].Prefix < commonPrefixes[j].Prefix })

	return xmlListObjectsV2Result{
		Xmlns:                 s3XMLNS,
		Name:                  d.Name,
		Prefix:                prefix,
		Delimiter:             delimiter,
		KeyCount:              len(contents) + len(commonPrefixes),
		MaxKeys:               maxKeys,
		IsTruncated:           isTruncated,
		ContinuationToken:     continuationToken,
		NextContinuationToken: nextToken,
		Contents:              contents,
		CommonPrefixes:        commonPrefixes,
	}, nil
}

func (s *Service) PutObject(ctx context.Context, bucketName, objectKey, contentType string, body io.Reader, size int64) (files.FileEntry, error) {
	d, err := s.driveSvc.GetByName(bucketName)
	if err != nil {
		return files.FileEntry{}, err
	}
	entry, _, err := s.filesSvc.Upload(ctx, d.ID, objectKey, contentType, body, size)
	return entry, err
}

func (s *Service) GetObjectMeta(bucketName, objectKey string) (drive.Drive, files.FileEntry, error) {
	d, err := s.driveSvc.GetByName(bucketName)
	if err != nil {
		return drive.Drive{}, files.FileEntry{}, err
	}
	entry, err := s.filesSvc.GetByPath(d.ID, objectKey)
	if err != nil {
		return d, files.FileEntry{}, err
	}
	return d, entry, nil
}

func (s *Service) StreamObjectRange(ctx context.Context, driveID, versionID string, start, end int64, dst io.Writer) error {
	return s.filesSvc.DownloadVersionRange(ctx, driveID, versionID, start, end, dst)
}

func (s *Service) DeleteObject(ctx context.Context, bucketName, objectKey string) error {
	d, err := s.driveSvc.GetByName(bucketName)
	if err != nil {
		return err
	}
	entry, err := s.filesSvc.GetByPath(d.ID, objectKey)
	if errors.Is(err, files.ErrFileNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.filesSvc.Trash(ctx, d.ID, entry.ID)
	return err
}

func (s *Service) CreateMultipartUpload(bucketName, objectKey, contentType string) (MultipartUpload, error) {
	if _, err := s.driveSvc.GetByName(bucketName); err != nil {
		return MultipartUpload{}, err
	}
	if _, err := platform.ValidateRelativePath(objectKey); err != nil {
		return MultipartUpload{}, err
	}
	u := MultipartUpload{
		UploadID:    uuid.NewString(),
		Bucket:      bucketName,
		ObjectKey:   objectKey,
		ContentType: contentType,
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.repo.CreateMultipart(u); err != nil {
		return MultipartUpload{}, err
	}
	return u, nil
}

func (s *Service) UploadPart(uploadID string, partNumber int, body io.Reader) (MultipartPart, error) {
	if partNumber < 1 || partNumber > 10000 {
		return MultipartPart{}, errors.New("invalid partNumber")
	}
	u, err := s.repo.GetMultipart(uploadID)
	if err != nil {
		return MultipartPart{}, err
	}
	partDir := filepath.Join(s.tempDir, "s3-multipart", u.UploadID)
	if err := os.MkdirAll(partDir, 0o700); err != nil {
		return MultipartPart{}, err
	}
	partPath := filepath.Join(partDir, fmt.Sprintf("part-%05d", partNumber))
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return MultipartPart{}, err
	}
	h := md5.New()
	n, err := io.Copy(io.MultiWriter(f, h), body)
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(partPath)
		return MultipartPart{}, err
	}
	if closeErr != nil {
		_ = os.Remove(partPath)
		return MultipartPart{}, closeErr
	}
	part := MultipartPart{
		UploadID:   uploadID,
		PartNumber: partNumber,
		ETag:       fmt.Sprintf(`"%s"`, hex.EncodeToString(h.Sum(nil))),
		Size:       n,
		TempPath:   partPath,
		CreatedAt:  time.Now().UTC(),
	}
	if err := s.repo.UpsertPart(part); err != nil {
		return MultipartPart{}, err
	}
	return part, nil
}

func (s *Service) CompleteMultipartUpload(ctx context.Context, uploadID string, requestedParts []xmlCompletePart) (files.FileEntry, error) {
	u, err := s.repo.GetMultipart(uploadID)
	if err != nil {
		return files.FileEntry{}, err
	}
	storedParts, err := s.repo.ListParts(uploadID)
	if err != nil {
		return files.FileEntry{}, err
	}
	partMap := make(map[int]MultipartPart, len(storedParts))
	for _, p := range storedParts {
		partMap[p.PartNumber] = p
	}

	var ordered []MultipartPart
	if len(requestedParts) > 0 {
		sort.Slice(requestedParts, func(i, j int) bool { return requestedParts[i].PartNumber < requestedParts[j].PartNumber })
		for _, rp := range requestedParts {
			p, ok := partMap[rp.PartNumber]
			if !ok {
				return files.FileEntry{}, fmt.Errorf("missing part %d", rp.PartNumber)
			}
			ordered = append(ordered, p)
		}
	} else {
		ordered = storedParts
	}

	var totalSize int64
	var opened []*os.File
	readers := make([]io.Reader, 0, len(ordered))
	for _, p := range ordered {
		f, err := os.Open(p.TempPath)
		if err != nil {
			for _, of := range opened {
				of.Close()
			}
			return files.FileEntry{}, err
		}
		opened = append(opened, f)
		readers = append(readers, f)
		totalSize += p.Size
	}
	defer func() {
		for _, of := range opened {
			of.Close()
		}
	}()

	entry, err := s.PutObject(ctx, u.Bucket, u.ObjectKey, u.ContentType, io.MultiReader(readers...), totalSize)
	if err != nil {
		return files.FileEntry{}, err
	}

	_ = s.repo.DeleteMultipart(uploadID)
	_ = os.RemoveAll(filepath.Join(s.tempDir, "s3-multipart", uploadID))
	return entry, nil
}

func (s *Service) AbortMultipartUpload(uploadID string) error {
	if _, err := s.repo.GetMultipart(uploadID); err != nil {
		return err
	}
	if err := s.repo.DeleteMultipart(uploadID); err != nil {
		return err
	}
	_ = os.RemoveAll(filepath.Join(s.tempDir, "s3-multipart", uploadID))
	return nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
