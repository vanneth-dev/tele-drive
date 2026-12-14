package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"localdrive/internal/app"
	"localdrive/internal/telegram"
)

func TestEnvSettingsEndpoints(t *testing.T) {
	dataDir := t.TempDir()
	application, err := app.New(app.Options{
		DataDir:  dataDir,
		Port:     8765,
		S3Port:   9000,
		Keyring:  newMemKeyring(),
		Telegram: telegram.NewFakeClient(),
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer application.Close(context.Background())

	// Unauthenticated GET must be rejected
	unauthReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/settings/env", nil)
	unauthReq.Host = "127.0.0.1:8765"
	unauthRec := httptest.NewRecorder()
	application.Router.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauthRec.Code)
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
		t.Fatalf("bootstrap failed: %d %s", bootRec.Code, bootRec.Body.String())
	}
	var cookies []*http.Cookie
	var csrf string
	for _, c := range bootRec.Result().Cookies() {
		cookies = append(cookies, c)
		if c.Name == "teledrive_csrf" {
			csrf = c.Value
		}
	}

	// Authenticated GET returns defaults
	getReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/settings/env", nil)
	getReq.Host = "127.0.0.1:8765"
	for _, c := range cookies {
		getReq.AddCookie(c)
	}
	getRec := httptest.NewRecorder()
	application.Router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings/env failed: %d %s", getRec.Code, getRec.Body.String())
	}

	// Authenticated PUT structured saves .env
	body := `{"mode":"structured","settings":{"port":8766,"s3Port":9001,"dbType":"sqlite"}}`
	putReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:8765/api/settings/env", bytes.NewBufferString(body))
	putReq.Host = "127.0.0.1:8765"
	putReq.Header.Set("Origin", "http://127.0.0.1:8765")
	putReq.Header.Set("Content-Type", "application/json")
	putReq.Header.Set("X-CSRF-Token", csrf)
	for _, c := range cookies {
		putReq.AddCookie(c)
	}
	putRec := httptest.NewRecorder()
	application.Router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT structured failed: %d %s", putRec.Code, putRec.Body.String())
	}
	var resp struct {
		Exists          bool `json:"exists"`
		RestartRequired bool `json:"restartRequired"`
		Settings        struct {
			Port   int `json:"port"`
			S3Port int `json:"s3Port"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(putRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.Exists || !resp.RestartRequired || resp.Settings.Port != 8766 || resp.Settings.S3Port != 9001 {
		t.Fatalf("unexpected PUT response: %+v", resp)
	}

	// Authenticated PUT raw rejects duplicate port
	badReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:8765/api/settings/env",
		bytes.NewBufferString(`{"mode":"raw","raw":"PORT=8766\nS3_PORT=8766\n"}`))
	badReq.Host = "127.0.0.1:8765"
	badReq.Header.Set("Origin", "http://127.0.0.1:8765")
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("X-CSRF-Token", csrf)
	for _, c := range cookies {
		badReq.AddCookie(c)
	}
	badRec := httptest.NewRecorder()
	application.Router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for duplicate ports, got %d", badRec.Code)
	}
}
