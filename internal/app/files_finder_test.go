package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"localdrive/internal/app"
	"localdrive/internal/telegram"
)

func TestFinderPreviewFolderZipAndBatchDownload(t *testing.T) {
	ctx := context.Background()
	fakeTG := telegram.NewFakeClient()
	application, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8765,
		Keyring:  newMemKeyring(),
		Telegram: fakeTG,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer application.Close(ctx)

	if err := fakeTG.Start(ctx, 12345, "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if err := fakeTG.LoginPhone(ctx, "+15551234567"); err != nil {
		t.Fatal(err)
	}
	if err := fakeTG.LoginCode(ctx, "12345"); err != nil {
		t.Fatal(err)
	}
	_, d, err := application.AuthSvc.CreateChannel(ctx, "Finder Test Drive")
	if err != nil {
		t.Fatal(err)
	}

	f1, _, err := application.FilesSvc.Upload(ctx, d.ID, "albums/2026/a.txt", "text/plain", strings.NewReader("alpha"), 5)
	if err != nil {
		t.Fatal(err)
	}
	f2, _, err := application.FilesSvc.Upload(ctx, d.ID, "albums/2026/b.txt", "text/plain", strings.NewReader("bravo"), 5)
	if err != nil {
		t.Fatal(err)
	}

	// Bootstrap local session
	bootReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/auth/bootstrap?redirect=0",
		strings.NewReader(`{"token":"`+application.AuthRepo.BootstrapToken()+`"}`))
	bootReq.Host = "127.0.0.1:8765"
	bootReq.Header.Set("Origin", "http://127.0.0.1:8765")
	bootReq.Header.Set("Content-Type", "application/json")
	bootRec := httptest.NewRecorder()
	application.Router.ServeHTTP(bootRec, bootReq)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("bootstrap failed: %d", bootRec.Code)
	}
	var cookies []*http.Cookie
	var csrf string
	for _, c := range bootRec.Result().Cookies() {
		cookies = append(cookies, c)
		if c.Name == "teledrive_csrf" {
			csrf = c.Value
		}
	}

	doReq := func(method, url, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Origin", "http://127.0.0.1:8765")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-CSRF-Token", csrf)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		application.Router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Inline preview sets Content-Disposition: inline
	prevRec := doReq(http.MethodGet, "http://127.0.0.1:8765/api/drives/"+d.ID+"/files/"+f1.ID+"/download?inline=1", "")
	if prevRec.Code != http.StatusOK {
		t.Fatalf("inline preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	if !strings.HasPrefix(prevRec.Header().Get("Content-Disposition"), "inline;") {
		t.Fatalf("expected inline Content-Disposition, got %q", prevRec.Header().Get("Content-Disposition"))
	}

	// 2. Folder download returns valid .zip with relative paths inside folder
	folderRec := doReq(http.MethodGet, "http://127.0.0.1:8765/api/drives/"+d.ID+"/folders/download?path=albums", "")
	if folderRec.Code != http.StatusOK {
		t.Fatalf("folder zip download failed: %d %s", folderRec.Code, folderRec.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(folderRec.Body.Bytes()), int64(folderRec.Body.Len()))
	if err != nil {
		t.Fatalf("invalid folder zip: %v", err)
	}
	gotFolderFiles := map[string]string{}
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		gotFolderFiles[zf.Name] = string(b)
	}
	if gotFolderFiles["2026/a.txt"] != "alpha" || gotFolderFiles["2026/b.txt"] != "bravo" {
		t.Fatalf("unexpected folder zip entries: %+v", gotFolderFiles)
	}

	// 3. Batch selected download-zip returns both selected files
	batchRec := doReq(http.MethodPost, "http://127.0.0.1:8765/api/drives/"+d.ID+"/files/download-zip",
		`{"fileIds":["`+f1.ID+`","`+f2.ID+`"]}`)
	if batchRec.Code != http.StatusOK {
		t.Fatalf("batch zip download failed: %d %s", batchRec.Code, batchRec.Body.String())
	}
	bzr, err := zip.NewReader(bytes.NewReader(batchRec.Body.Bytes()), int64(batchRec.Body.Len()))
	if err != nil {
		t.Fatalf("invalid batch zip: %v", err)
	}
	if len(bzr.File) != 2 {
		t.Fatalf("expected 2 files in batch zip, got %d", len(bzr.File))
	}
}
