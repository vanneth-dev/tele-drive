package app_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"localdrive/internal/app"
	"localdrive/internal/crypto"
	"localdrive/internal/middleware"
	"localdrive/internal/modules/backup"
	"localdrive/internal/modules/files"
	"localdrive/internal/platform"
	"localdrive/internal/telegram"
)

type memKeyring struct {
	mu      sync.Mutex
	entries map[string]string
	locked  bool
}

func newMemKeyring() *memKeyring {
	return &memKeyring{entries: make(map[string]string)}
}

func (m *memKeyring) Get(service, account string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locked {
		return "", fmt.Errorf("%w: %s", platform.ErrKeyringUnavailable, platform.KeyringInstructions())
	}
	v, ok := m.entries[service+"/"+account]
	if !ok {
		return "", platform.ErrKeyringNotFound
	}
	return v, nil
}

func (m *memKeyring) Set(service, account, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locked {
		return fmt.Errorf("%w: %s", platform.ErrKeyringUnavailable, platform.KeyringInstructions())
	}
	m.entries[service+"/"+account] = value
	return nil
}

func (m *memKeyring) Delete(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locked {
		return fmt.Errorf("%w: %s", platform.ErrKeyringUnavailable, platform.KeyringInstructions())
	}
	delete(m.entries, service+"/"+account)
	return nil
}

func TestFullUserJourneyAndRebuild(t *testing.T) {
	ctx := context.Background()
	fakeTG := telegram.NewFakeClient()
	kr1 := newMemKeyring()
	dataDir1 := t.TempDir()

	app1, err := app.New(app.Options{
		DataDir:  dataDir1,
		Port:     8765,
		Keyring:  kr1,
		Telegram: fakeTG,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer app1.Close(ctx)

	if err := fakeTG.Start(ctx, 12345, "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := fakeTG.LoginPhone(ctx, "+15551234567"); err != nil {
		t.Fatalf("LoginPhone: %v", err)
	}
	if err := fakeTG.LoginCode(ctx, "12345"); err != nil {
		t.Fatalf("LoginCode: %v", err)
	}

	ch, d, err := app1.AuthSvc.CreateChannel(ctx, "My Private Drive")
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	const passphrase = "correct-horse-battery-staple"
	d, err = app1.DriveSvc.EnableEncryption(ctx, d.ID, passphrase)
	if err != nil {
		t.Fatalf("EnableEncryption: %v", err)
	}

	localFolder := t.TempDir()
	folder, err := app1.BackupSvc.ApproveFolder(d.ID, localFolder)
	if err != nil {
		t.Fatalf("ApproveFolder: %v", err)
	}

	bytesA := []byte("version-one-secret-payload-AAAA")
	bytesB := []byte("version-two-modified-payload-BBBBBBBB")

	remoteRel := "backups/" + filepath.Base(localFolder) + "/notes/secret-report.txt"
	fileA, verA, err := app1.FilesSvc.Upload(ctx, d.ID, remoteRel, "text/plain", bytes.NewReader(bytesA), int64(len(bytesA)))
	if err != nil {
		t.Fatalf("Upload A: %v", err)
	}

	msgs, err := fakeTG.ListObjects(ctx, ch.ID, "manifest.")
	if err != nil || len(msgs) == 0 {
		t.Fatalf("expected manifest objects in fake Telegram, got %d, err=%v", len(msgs), err)
	}
	for _, m := range msgs {
		if strings.Contains(m.Caption, "secret-report.txt") {
			t.Fatalf("encrypted caption leaked plaintext filename: %s", m.Caption)
		}
		raw, _ := fakeTG.RawObjectBytes(ch.ID, m.ObjectKey)
		if bytes.Contains(raw, []byte("secret-report.txt")) {
			t.Fatalf("encrypted manifest body leaked plaintext filename")
		}
	}
	for _, cRef := range verA.Chunks {
		raw, _ := fakeTG.RawObjectBytes(ch.ID, cRef.ObjectKey)
		if bytes.Contains(raw, bytesA) {
			t.Fatalf("encrypted chunk leaked plaintext content")
		}
	}

	localFilePath := filepath.Join(localFolder, "notes", "secret-report.txt")
	if err := os.MkdirAll(filepath.Dir(localFilePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localFilePath, bytesB, 0o600); err != nil {
		t.Fatal(err)
	}

	syncRes, err := app1.BackupSvc.SyncFolder(ctx, folder.ID)
	if err != nil {
		t.Fatalf("SyncFolder: %v", err)
	}
	if syncRes.Uploaded != 1 {
		t.Fatalf("expected 1 uploaded file, got %+v", syncRes)
	}

	syncRes2, err := app1.BackupSvc.SyncFolder(ctx, folder.ID)
	if err != nil {
		t.Fatalf("second SyncFolder: %v", err)
	}
	if syncRes2.Uploaded != 0 || syncRes2.Skipped != 1 {
		t.Fatalf("expected unchanged file to be skipped, got %+v", syncRes2)
	}

	if err := os.Remove(localFilePath); err != nil {
		t.Fatal(err)
	}
	_, _ = app1.BackupSvc.SyncFolder(ctx, folder.ID)

	versionsBeforeRestart, err := app1.FilesSvc.ListVersions(d.ID, fileA.ID)
	if err != nil || len(versionsBeforeRestart) != 2 {
		t.Fatalf("expected 2 versions preserved after local delete, got %d, err=%v", len(versionsBeforeRestart), err)
	}
	app1.Close(ctx)

	dataDir2 := t.TempDir()
	kr2 := newMemKeyring()
	app2, err := app.New(app.Options{
		DataDir:  dataDir2,
		Port:     8765,
		Keyring:  kr2,
		Telegram: fakeTG,
	})
	if err != nil {
		t.Fatalf("app2.New: %v", err)
	}
	defer app2.Close(ctx)

	d2, err := app2.DriveSvc.EnsureDriveForChannel(ctx, ch.ID, ch.Title, true)
	if err != nil {
		t.Fatalf("EnsureDriveForChannel: %v", err)
	}
	if _, err := app2.DriveSvc.RecoverEncryption(ctx, d2.ID, "wrong-passphrase"); !errors.Is(err, crypto.ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase, got %v", err)
	}
	if _, err := app2.DriveSvc.RecoverEncryption(ctx, d2.ID, passphrase); err != nil {
		t.Fatalf("RecoverEncryption: %v", err)
	}

	rebuilt, err := app2.DriveSvc.Rebuild(ctx, d2.ID)
	if err != nil || rebuilt != 2 {
		t.Fatalf("expected 2 rebuilt versions, got %d, err=%v", rebuilt, err)
	}

	rebuiltFile, err := app2.FilesSvc.GetByPath(d2.ID, remoteRel)
	if err != nil {
		t.Fatalf("GetByPath after rebuild: %v", err)
	}
	rebuiltVersions, err := app2.FilesSvc.ListVersions(d2.ID, rebuiltFile.ID)
	if err != nil || len(rebuiltVersions) != 2 {
		t.Fatalf("expected 2 rebuilt versions, got %d, err=%v", len(rebuiltVersions), err)
	}

	restoreDir := t.TempDir()
	restoreFolder, err := app2.BackupSvc.ApproveFolder(d2.ID, restoreDir)
	if err != nil {
		t.Fatalf("ApproveFolder restoreDir: %v", err)
	}

	var v1ID, v2ID string
	for _, v := range rebuiltVersions {
		if v.VersionNum == 1 {
			v1ID = v.ID
		} else if v.VersionNum == 2 {
			v2ID = v.ID
		}
	}

	out1, err := app2.BackupSvc.RestoreVersionToFolder(ctx, restoreFolder.ID, v1ID, "restored/v1.txt")
	if err != nil {
		t.Fatalf("RestoreVersion v1: %v", err)
	}
	out2, err := app2.BackupSvc.RestoreVersionToFolder(ctx, restoreFolder.ID, v2ID, "restored/v2.txt")
	if err != nil {
		t.Fatalf("RestoreVersion v2: %v", err)
	}

	got1, _ := os.ReadFile(out1)
	got2, _ := os.ReadFile(out2)
	if !bytes.Equal(got1, bytesA) {
		t.Fatalf("v1 mismatch: got %q want %q", got1, bytesA)
	}
	if !bytes.Equal(got2, bytesB) {
		t.Fatalf("v2 mismatch: got %q want %q", got2, bytesB)
	}

	if _, err := app2.BackupSvc.RestoreVersionToFolder(ctx, restoreFolder.ID, v1ID, "restored/v2.txt"); !errors.Is(err, backup.ErrRestoreTargetExists) {
		t.Fatalf("expected ErrRestoreTargetExists when overwriting existing file, got %v", err)
	}
}

func TestS3GatewayRoundTrip(t *testing.T) {
	ctx := context.Background()
	fakeTG := telegram.NewFakeClient()
	kr := newMemKeyring()
	application, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8765,
		S3Port:   9000,
		Keyring:  kr,
		Telegram: fakeTG,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer application.Close(ctx)

	_ = fakeTG.Start(ctx, 12345, "0123456789abcdef0123456789abcdef")
	_ = fakeTG.LoginPhone(ctx, "+15551234567")
	_ = fakeTG.LoginCode(ctx, "12345")

	key, err := application.S3Svc.CreateKey("test-client")
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	s3Router := application.S3Svc.NewGatewayRouter()

	doS3 := func(method, target string, body []byte, extraHeaders map[string]string, sign bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:9000"+target, bytes.NewReader(body))
		req.Host = "127.0.0.1:9000"
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		if sign {
			middleware.SignRequestSigV4(req, key.AccessKeyID, key.SecretAccessKey, "us-east-1", "s3", body, time.Now().UTC())
		}
		rec := httptest.NewRecorder()
		s3Router.ServeHTTP(rec, req)
		return rec
	}

	if rec := doS3(http.MethodGet, "/", nil, nil, false); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unsigned S3 request, got %d", rec.Code)
	}

	if rec := doS3(http.MethodPut, "/photos-bucket", nil, nil, true); rec.Code != http.StatusOK {
		t.Fatalf("CreateBucket failed: %d %s", rec.Code, rec.Body.String())
	}

	if rec := doS3(http.MethodHead, "/photos-bucket", nil, nil, true); rec.Code != http.StatusOK {
		t.Fatalf("HeadBucket failed: %d", rec.Code)
	}

	if rec := doS3(http.MethodGet, "/", nil, nil, true); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<Name>photos-bucket</Name>") {
		t.Fatalf("ListBuckets failed: %d %s", rec.Code, rec.Body.String())
	}

	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	if rec := doS3(http.MethodPut, "/photos-bucket/2026/trip.txt", payload, map[string]string{"Content-Type": "text/plain"}, true); rec.Code != http.StatusOK {
		t.Fatalf("PutObject failed: %d %s", rec.Code, rec.Body.String())
	}

	if rec := doS3(http.MethodHead, "/photos-bucket/2026/trip.txt", nil, nil, true); rec.Code != http.StatusOK || rec.Header().Get("Content-Length") != fmt.Sprintf("%d", len(payload)) {
		t.Fatalf("HeadObject failed: %d headers=%v", rec.Code, rec.Header())
	}

	if rec := doS3(http.MethodGet, "/photos-bucket?list-type=2&prefix=2026/&delimiter=/", nil, nil, true); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<Key>2026/trip.txt</Key>") {
		t.Fatalf("ListObjectsV2 failed: %d %s", rec.Code, rec.Body.String())
	}

	if rec := doS3(http.MethodGet, "/photos-bucket/2026/trip.txt", nil, nil, true); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("GetObject full failed: %d %q", rec.Code, rec.Body.String())
	}

	if rec := doS3(http.MethodGet, "/photos-bucket/2026/trip.txt", nil, map[string]string{"Range": "bytes=10-19"}, true); rec.Code != http.StatusPartialContent || rec.Body.String() != "abcdefghij" {
		t.Fatalf("GetObject range failed: %d %q", rec.Code, rec.Body.String())
	}

	initRec := doS3(http.MethodPost, "/photos-bucket/big/archive.bin?uploads", nil, nil, true)
	if initRec.Code != http.StatusOK {
		t.Fatalf("CreateMultipartUpload failed: %d %s", initRec.Code, initRec.Body.String())
	}
	var initXML struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.Unmarshal(initRec.Body.Bytes(), &initXML); err != nil || initXML.UploadID == "" {
		t.Fatalf("invalid InitiateMultipartUploadResult: %s", initRec.Body.String())
	}

	part1 := []byte("PART-ONE-DATA-")
	part2 := []byte("PART-TWO-DATA!")
	p1Rec := doS3(http.MethodPut, fmt.Sprintf("/photos-bucket/big/archive.bin?partNumber=1&uploadId=%s", initXML.UploadID), part1, nil, true)
	p2Rec := doS3(http.MethodPut, fmt.Sprintf("/photos-bucket/big/archive.bin?partNumber=2&uploadId=%s", initXML.UploadID), part2, nil, true)
	if p1Rec.Code != http.StatusOK || p2Rec.Code != http.StatusOK {
		t.Fatalf("UploadPart failed: p1=%d p2=%d", p1Rec.Code, p2Rec.Code)
	}

	completeBody := []byte(fmt.Sprintf(
		`<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>%s</ETag></Part><Part><PartNumber>2</PartNumber><ETag>%s</ETag></Part></CompleteMultipartUpload>`,
		p1Rec.Header().Get("ETag"), p2Rec.Header().Get("ETag"),
	))
	compRec := doS3(http.MethodPost, fmt.Sprintf("/photos-bucket/big/archive.bin?uploadId=%s", initXML.UploadID), completeBody, nil, true)
	if compRec.Code != http.StatusOK {
		t.Fatalf("CompleteMultipartUpload failed: %d %s", compRec.Code, compRec.Body.String())
	}

	getMP := doS3(http.MethodGet, "/photos-bucket/big/archive.bin", nil, nil, true)
	if getMP.Code != http.StatusOK || getMP.Body.String() != "PART-ONE-DATA-PART-TWO-DATA!" {
		t.Fatalf("GetObject multipart mismatch: %d %q", getMP.Code, getMP.Body.String())
	}

	if rec := doS3(http.MethodDelete, "/photos-bucket/2026/trip.txt", nil, nil, true); rec.Code != http.StatusNoContent {
		t.Fatalf("DeleteObject failed: %d", rec.Code)
	}
	if rec := doS3(http.MethodGet, "/photos-bucket/2026/trip.txt", nil, nil, true); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after DeleteObject, got %d", rec.Code)
	}

	if err := application.S3Svc.RevokeKey(key.AccessKeyID); err != nil {
		t.Fatalf("RevokeKey: %v", err)
	}
	if rec := doS3(http.MethodGet, "/", nil, nil, true); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after key revocation, got %d", rec.Code)
	}
}

func TestEdgeCasesAndSecurity(t *testing.T) {
	ctx := context.Background()
	fakeTG := telegram.NewFakeClient()
	kr := newMemKeyring()

	application, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8765,
		Keyring:  kr,
		Telegram: fakeTG,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer application.Close(ctx)

	_ = fakeTG.Start(ctx, 12345, "0123456789abcdef0123456789abcdef")
	_ = fakeTG.LoginPhone(ctx, "+15551234567")
	_ = fakeTG.LoginCode(ctx, "12345")
	_, d, err := application.AuthSvc.CreateChannel(ctx, "Security Drive")
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	t.Run("InterruptedTransferAndFloodWaitIdempotentRetry", func(t *testing.T) {
		application.FilesSvc.SetChunkSizeOverride(16)
		defer application.FilesSvc.SetChunkSizeOverride(0)

		data := []byte("0123456789abcdefGHIJKLMNOPQRSTUV")
		fakeTG.FloodWaitCount = 1
		fakeTG.FailNextUploads = 1
		if _, _, err := application.FilesSvc.Upload(ctx, d.ID, "retry/file.bin", "application/octet-stream", bytes.NewReader(data), int64(len(data))); err == nil {
			t.Fatalf("expected simulated interruption error")
		}

		fakeTG.FailAfterCommitUploads = 1
		if _, _, err := application.FilesSvc.Upload(ctx, d.ID, "retry/file.bin", "application/octet-stream", bytes.NewReader(data), int64(len(data))); err == nil {
			t.Fatalf("expected simulated post-commit error")
		}

		entry, ver, err := application.FilesSvc.Upload(ctx, d.ID, "retry/file.bin", "application/octet-stream", bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("retry upload failed: %v", err)
		}
		_, verDup, err := application.FilesSvc.Upload(ctx, d.ID, "retry/file.bin", "application/octet-stream", bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("idempotent re-upload failed: %v", err)
		}
		if ver.ID != verDup.ID {
			t.Fatalf("expected idempotent retry to keep single version")
		}
		versions, _ := application.FilesSvc.ListVersions(d.ID, entry.ID)
		if len(versions) != 1 {
			t.Fatalf("expected 1 version, got %d", len(versions))
		}
		var out bytes.Buffer
		if _, err := application.FilesSvc.DownloadVersion(ctx, d.ID, ver.ID, &out); err != nil {
			t.Fatalf("DownloadVersion: %v", err)
		}
		if !bytes.Equal(out.Bytes(), data) {
			t.Fatalf("downloaded bytes mismatch")
		}
	})

	t.Run("PathSafetyAndSymlinkEscape", func(t *testing.T) {
		badPaths := []string{
			"../escape.txt",
			"a/../../escape.txt",
			"/etc/passwd",
			`C:\Windows\System32\cmd.exe`,
			"CON",
			"sub/NUL.txt",
			"COM1",
			"LPT9.log",
			"trailingdot.",
		}
		for _, p := range badPaths {
			if _, err := platform.ValidateRelativePath(p); err == nil {
				t.Errorf("expected path %q to be rejected", p)
			}
		}

		unicodePath := "日本語/résumé-🚀.txt"
		if _, _, err := application.FilesSvc.Upload(ctx, d.ID, unicodePath, "text/plain", strings.NewReader("ok"), 2); err != nil {
			t.Fatalf("expected Unicode filename to succeed, got %v", err)
		}

		if _, _, err := application.FilesSvc.Upload(ctx, d.ID, "Report.txt", "text/plain", strings.NewReader("1"), 1); err != nil {
			t.Fatal(err)
		}
		if _, _, err := application.FilesSvc.Upload(ctx, d.ID, "report.txt", "text/plain", strings.NewReader("2"), 1); !errors.Is(err, files.ErrCaseCollision) {
			t.Fatalf("expected ErrCaseCollision, got %v", err)
		}

		if runtime.GOOS != "windows" {
			root := t.TempDir()
			outside := t.TempDir()
			outsideFile := filepath.Join(outside, "secret.txt")
			_ = os.WriteFile(outsideFile, []byte("secret"), 0o600)
			if err := os.Symlink(outside, filepath.Join(root, "escape-link")); err != nil {
				t.Fatal(err)
			}
			if _, err := platform.SafeJoin(root, "escape-link/secret.txt"); !errors.Is(err, platform.ErrSymlinkEscape) {
				t.Fatalf("expected ErrSymlinkEscape, got %v", err)
			}
		}
	})

	t.Run("LockedKeyringRefusalNoPlaintextFallback", func(t *testing.T) {
		lockedKR := newMemKeyring()
		lockedKR.locked = true
		lockedCrypto := crypto.NewService(lockedKR)
		gotdClient := telegram.NewGotdClient(t.TempDir(), lockedCrypto)
		err := gotdClient.Start(ctx, 12345, "0123456789abcdef0123456789abcdef")
		if !platform.IsKeyringUnavailable(err) {
			t.Fatalf("expected ErrKeyringUnavailable, got %v", err)
		}
		if _, _, err := lockedCrypto.SetupDriveEncryption("9999", "super-secret-pass"); !platform.IsKeyringUnavailable(err) {
			t.Fatalf("expected ErrKeyringUnavailable on SetupDriveEncryption, got %v", err)
		}
	})

	t.Run("HostOriginCSRFAndLocalAuthRejection", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "http://evil.com:8765/api/auth/status", nil)
		req.Host = "evil.com:8765"
		rec := httptest.NewRecorder()
		application.Router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for foreign Host, got %d", rec.Code)
		}

		req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/drives", strings.NewReader(`{"name":"x"}`))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Origin", "https://evil.example")
		rec = httptest.NewRecorder()
		application.Router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for foreign Origin, got %d", rec.Code)
		}

		req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/drives", nil)
		req.Host = "127.0.0.1:8765"
		rec = httptest.NewRecorder()
		application.Router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 without local auth token/cookie, got %d", rec.Code)
		}

		bootReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/auth/bootstrap?redirect=0",
			strings.NewReader(fmt.Sprintf(`{"token":"%s"}`, application.AuthRepo.BootstrapToken())))
		bootReq.Host = "127.0.0.1:8765"
		bootReq.Header.Set("Content-Type", "application/json")
		bootRec := httptest.NewRecorder()
		application.Router.ServeHTTP(bootRec, bootReq)
		if bootRec.Code != http.StatusOK {
			t.Fatalf("bootstrap failed: %d", bootRec.Code)
		}
		cookies := bootRec.Result().Cookies()

		noCsrfReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/drives", strings.NewReader(`{"name":"csrf-test"}`))
		noCsrfReq.Host = "127.0.0.1:8765"
		noCsrfReq.Header.Set("Origin", "http://127.0.0.1:8765")
		for _, c := range cookies {
			noCsrfReq.AddCookie(c)
		}
		noCsrfRec := httptest.NewRecorder()
		application.Router.ServeHTTP(noCsrfRec, noCsrfReq)
		if noCsrfRec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for missing CSRF token, got %d", noCsrfRec.Code)
		}

		withCsrfReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/drives", strings.NewReader(`{"name":"csrf-ok"}`))
		withCsrfReq.Host = "127.0.0.1:8765"
		withCsrfReq.Header.Set("Origin", "http://127.0.0.1:8765")
		withCsrfReq.Header.Set("X-CSRF-Token", application.AuthRepo.CSRFToken())
		withCsrfReq.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			withCsrfReq.AddCookie(c)
		}
		withCsrfRec := httptest.NewRecorder()
		application.Router.ServeHTTP(withCsrfRec, withCsrfReq)
		if withCsrfRec.Code != http.StatusCreated {
			t.Fatalf("expected 201 with valid CSRF token, got %d %s", withCsrfRec.Code, withCsrfRec.Body.String())
		}
	})

	t.Run("UnauthorizedChannelAndDisconnectRevocationError", func(t *testing.T) {
		if _, err := fakeTG.UploadObject(ctx, "999999", "unauth.bin", "", strings.NewReader("x"), 1, nil); !errors.Is(err, telegram.ErrChannelNotAllowed) {
			t.Fatalf("expected ErrChannelNotAllowed, got %v", err)
		}
		fakeTG.FailLogout = true
		err := application.AuthSvc.Disconnect(ctx)
		if !errors.Is(err, telegram.ErrRevocationFailed) {
			t.Fatalf("expected ErrRevocationFailed on Disconnect, got %v", err)
		}
	})
}

var _ = io.Discard
