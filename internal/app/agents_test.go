package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"localdrive/internal/app"
	"localdrive/internal/modules/agents"
	"localdrive/internal/telegram"
)

type fakeAgentRunner struct {
	lastCLI      string
	lastWsDir    string
	lastPrompt   string
	lastImages   []string
	stagedOnDisk []string
	stagedBytes  map[string][]byte
}

func (f *fakeAgentRunner) Detect() []agents.DetectedCLI {
	return []agents.DetectedCLI{
		{ID: "agy", Name: "Antigravity (agy)", BinaryPath: "/usr/bin/agy", Available: true},
		{ID: "codex", Name: "OpenAI Codex (codex)", BinaryPath: "/usr/bin/codex", Available: true},
		{ID: "claude", Name: "Claude Code (claude)", BinaryPath: "/usr/bin/claude", Available: true},
	}
}

func (f *fakeAgentRunner) Run(_ context.Context, cliID, workspaceDir, prompt string, imagePaths []string) (string, error) {
	f.lastCLI = cliID
	f.lastWsDir = workspaceDir
	f.lastPrompt = prompt
	f.lastImages = append([]string(nil), imagePaths...)
	f.stagedBytes = make(map[string][]byte)

	_ = filepath.Walk(workspaceDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(workspaceDir, p)
		rel = filepath.ToSlash(rel)
		f.stagedOnDisk = append(f.stagedOnDisk, rel)
		b, _ := os.ReadFile(p)
		f.stagedBytes[rel] = b
		return nil
	})
	return "Found 1 eFootball win for vanneth in photos/efootball-win-vanneth.png (3-1).", nil
}

func TestAgentAccessGroupsAndChat(t *testing.T) {
	ctx := context.Background()
	fakeTG := telegram.NewFakeClient()
	runner := &fakeAgentRunner{}

	application, err := app.New(app.Options{
		DataDir:     t.TempDir(),
		Port:        8765,
		Keyring:     newMemKeyring(),
		Telegram:    fakeTG,
		AgentRunner: runner,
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
	_, d, err := application.AuthSvc.CreateChannel(ctx, "Agent Test Drive")
	if err != nil {
		t.Fatal(err)
	}

	// Upload 3 files: 1 image in photos/, 1 txt in photos/, 1 secret image in private/
	photoBytes := []byte("FAKEPNG-efootball-vanneth-3-1")
	if _, _, err := application.FilesSvc.Upload(ctx, d.ID, "photos/efootball-win-vanneth.png", "image/png", bytes.NewReader(photoBytes), int64(len(photoBytes))); err != nil {
		t.Fatal(err)
	}
	if _, _, err := application.FilesSvc.Upload(ctx, d.ID, "photos/notes.txt", "text/plain", strings.NewReader("ignore me"), 9); err != nil {
		t.Fatal(err)
	}
	if _, _, err := application.FilesSvc.Upload(ctx, d.ID, "private/secret.png", "image/png", strings.NewReader("secret"), 6); err != nil {
		t.Fatal(err)
	}

	// Unauthenticated request must fail with 401
	unauth := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/agents/groups", nil)
	unauth.Host = "127.0.0.1:8765"
	unauthRec := httptest.NewRecorder()
	application.Router.ServeHTTP(unauthRec, unauth)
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

	doJSON := func(method, url, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Origin", "http://127.0.0.1:8765")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		application.Router.ServeHTTP(rec, req)
		return rec
	}

	// Create Access Group scoped strictly to photos/ images
	createRec := doJSON(http.MethodPost, "http://127.0.0.1:8765/api/agents/groups",
		`{"driveId":"`+d.ID+`","name":"eFootball Photos","prefixes":["photos"],"fileFilter":"images","maxFiles":20}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create group failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Group agents.AccessGroup `json:"group"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// Send chat prompt using codex CLI
	chatRec := doJSON(http.MethodPost, "http://127.0.0.1:8765/api/agents/groups/"+created.Group.ID+"/chat",
		`{"agentCli":"codex","prompt":"Check all eFootball results that I won for vanneth"}`)
	if chatRec.Code != http.StatusOK {
		t.Fatalf("chat failed: %d %s", chatRec.Code, chatRec.Body.String())
	}

	// Verify ONLY photos/efootball-win-vanneth.png was staged (strict access group enforcement!)
	if len(runner.stagedOnDisk) != 1 || runner.stagedOnDisk[0] != "photos/efootball-win-vanneth.png" {
		t.Fatalf("expected ONLY photos/efootball-win-vanneth.png staged, got %v", runner.stagedOnDisk)
	}
	if !bytes.Equal(runner.stagedBytes["photos/efootball-win-vanneth.png"], photoBytes) {
		t.Fatalf("staged image bytes mismatch")
	}
	if len(runner.lastImages) != 1 {
		t.Fatalf("expected 1 image attached for multimodal CLI, got %d", len(runner.lastImages))
	}

	// Verify temporary workspace was cleaned up after CLI exited
	if _, err := os.Stat(runner.lastWsDir); !os.IsNotExist(err) {
		t.Fatalf("expected temp workspace %s to be cleaned up, stat err=%v", runner.lastWsDir, err)
	}

	// Verify chat history persisted
	histRec := doJSON(http.MethodGet, "http://127.0.0.1:8765/api/agents/groups/"+created.Group.ID+"/messages", "")
	if histRec.Code != http.StatusOK {
		t.Fatalf("list messages failed: %d", histRec.Code)
	}
	var hist struct {
		Messages []agents.ChatMessage `json:"messages"`
	}
	if err := json.Unmarshal(histRec.Body.Bytes(), &hist); err != nil {
		t.Fatal(err)
	}
	if len(hist.Messages) != 2 || hist.Messages[0].Role != "user" || hist.Messages[1].Role != "assistant" {
		t.Fatalf("expected 2 persisted messages (user+assistant), got %+v", hist.Messages)
	}

	// Test Telegram Group Access Group flow (listing Telegram groups + exporting group messages & photos)
	fakeTG.SeedGroupMessage(
		telegram.ChatGroup{ID: "channel:999111", Title: "eFootball Squad", Kind: "supergroup"},
		telegram.GroupMessage{
			MessageID: 42,
			Sender:    "Vanneth",
			Text:      "GG 3-1 win!",
			HasPhoto:  true,
			MediaFile: "match42.jpg",
		},
		[]byte("FAKEJPG-vanneth-3-1"),
	)

	tgListRec := doJSON(http.MethodGet, "http://127.0.0.1:8765/api/agents/telegram-groups", "")
	if tgListRec.Code != http.StatusOK {
		t.Fatalf("list telegram groups failed: %d %s", tgListRec.Code, tgListRec.Body.String())
	}
	if !strings.Contains(tgListRec.Body.String(), "eFootball Squad") {
		t.Fatalf("expected eFootball Squad in telegram groups response, got %s", tgListRec.Body.String())
	}

	tgCreateRec := doJSON(http.MethodPost, "http://127.0.0.1:8765/api/agents/groups",
		`{"driveId":"`+d.ID+`","name":"eFootball Squad","sourceType":"telegram_group","telegramGroupId":"channel:999111","telegramGroupTitle":"eFootball Squad","fileFilter":"images","maxFiles":20}`)
	if tgCreateRec.Code != http.StatusCreated {
		t.Fatalf("create telegram_group access group failed: %d %s", tgCreateRec.Code, tgCreateRec.Body.String())
	}
	var tgCreated struct {
		Group agents.AccessGroup `json:"group"`
	}
	if err := json.Unmarshal(tgCreateRec.Body.Bytes(), &tgCreated); err != nil {
		t.Fatal(err)
	}

	runner.stagedOnDisk = nil
	runner.lastImages = nil
	tgChatRec := doJSON(http.MethodPost, "http://127.0.0.1:8765/api/agents/groups/"+tgCreated.Group.ID+"/chat",
		`{"agentCli":"agy","prompt":"check all eFootball wins for vanneth in this group"}`)
	if tgChatRec.Code != http.StatusOK {
		t.Fatalf("telegram group chat failed: %d %s", tgChatRec.Code, tgChatRec.Body.String())
	}
	if len(runner.lastImages) != 1 {
		t.Fatalf("expected 1 exported group photo attached, got %d (staged=%v)", len(runner.lastImages), runner.stagedOnDisk)
	}
	if !strings.Contains(string(runner.stagedBytes["messages.txt"]), "GG 3-1 win!") {
		t.Fatalf("expected messages.txt transcript to contain group message, got %q", string(runner.stagedBytes["messages.txt"]))
	}
}
