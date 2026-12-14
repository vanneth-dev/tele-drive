package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"localdrive/internal/modules/files"
	"localdrive/internal/platform"
	"localdrive/internal/telegram"
)

const (
	defaultMaxFiles  = 50
	hardMaxFiles     = 200
	maxStagedBytes   = 250 * 1024 * 1024 // 250 MB cap per chat turn
)

type Service struct {
	repo         *Repository
	filesSvc     *files.Service
	tg           telegram.Adapter
	runner       CLIRunner
	workspaceDir string
}

func NewService(repo *Repository, filesSvc *files.Service, tg telegram.Adapter, runner CLIRunner, dataDir string) *Service {
	if runner == nil {
		runner = NewLocalCLIRunner()
	}
	return &Service{
		repo:         repo,
		filesSvc:     filesSvc,
		tg:           tg,
		runner:       runner,
		workspaceDir: filepath.Join(dataDir, "agent-workspaces"),
	}
}

func (s *Service) ListTelegramGroups(ctx context.Context) ([]telegram.ChatGroup, error) {
	if s.tg == nil {
		return nil, telegram.ErrNotConnected
	}
	return s.tg.ListGroups(ctx)
}

func normalizeFilter(f string) string {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case FilterImages:
		return FilterImages
	case FilterDocs:
		return FilterDocs
	default:
		return FilterAll
	}
}

func normalizePrefixes(prefixes []string) ([]string, error) {
	seen := make(map[string]bool)
	var out []string
	for _, raw := range prefixes {
		p := strings.Trim(strings.TrimSpace(raw), "/")
		if p == "" {
			if !seen[""] {
				seen[""] = true
				out = append(out, "")
			}
			continue
		}
		if _, err := platform.ValidateRelativePath(p); err != nil {
			return nil, fmt.Errorf("invalid folder prefix %q: %w", raw, err)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out, nil
}

func clampMaxFiles(n int) int {
	if n <= 0 {
		return defaultMaxFiles
	}
	if n > hardMaxFiles {
		return hardMaxFiles
	}
	return n
}

func (s *Service) DetectCLIs() []DetectedCLI {
	return s.runner.Detect()
}

func normalizeSourceType(src string) string {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case SourceTelegramGroup, "telegram", "group":
		return SourceTelegramGroup
	default:
		return SourceDrive
	}
}

func (s *Service) CreateGroup(driveID, name, sourceType, telegramGroupID, telegramGroupTitle string, prefixes []string, fileFilter string, maxFiles int) (AccessGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return AccessGroup{}, errors.New("group name is required")
	}
	if strings.TrimSpace(driveID) == "" {
		return AccessGroup{}, errors.New("driveId is required")
	}
	src := normalizeSourceType(sourceType)
	var cleanPrefixes []string
	var err error
	if src == SourceTelegramGroup {
		telegramGroupID = strings.TrimSpace(telegramGroupID)
		if telegramGroupID == "" {
			return AccessGroup{}, errors.New("telegramGroupId is required when sourceType is telegram_group")
		}
		cleanPrefixes = []string{}
	} else {
		cleanPrefixes, err = normalizePrefixes(prefixes)
		if err != nil {
			return AccessGroup{}, err
		}
	}
	g := AccessGroup{
		ID:                 uuid.NewString(),
		DriveID:            driveID,
		Name:               name,
		SourceType:         src,
		TelegramGroupID:    telegramGroupID,
		TelegramGroupTitle: strings.TrimSpace(telegramGroupTitle),
		Prefixes:           cleanPrefixes,
		FileFilter:         normalizeFilter(fileFilter),
		MaxFiles:           clampMaxFiles(maxFiles),
		CreatedAt:          time.Now().UTC(),
	}
	if err := s.repo.CreateGroup(g); err != nil {
		return AccessGroup{}, err
	}
	return g, nil
}

func (s *Service) UpdateGroup(id, name string, prefixes []string, fileFilter string, maxFiles int) (AccessGroup, error) {
	existing, err := s.repo.GetGroupByID(id)
	if err != nil {
		return AccessGroup{}, err
	}
	name = strings.TrimSpace(name)
	if name != "" {
		existing.Name = name
	}
	if prefixes != nil {
		cleanPrefixes, err := normalizePrefixes(prefixes)
		if err != nil {
			return AccessGroup{}, err
		}
		existing.Prefixes = cleanPrefixes
	}
	if strings.TrimSpace(fileFilter) != "" {
		existing.FileFilter = normalizeFilter(fileFilter)
	}
	if maxFiles > 0 {
		existing.MaxFiles = clampMaxFiles(maxFiles)
	}
	if err := s.repo.UpdateGroup(existing); err != nil {
		return AccessGroup{}, err
	}
	return existing, nil
}

func (s *Service) DeleteGroup(id string) error {
	return s.repo.DeleteGroup(id)
}

func (s *Service) ListGroups(driveID string) ([]AccessGroup, error) {
	return s.repo.ListGroups(driveID)
}

func (s *Service) ListMessages(groupID string) ([]ChatMessage, error) {
	return s.repo.ListMessages(groupID, 100)
}

func (s *Service) ClearMessages(groupID string) error {
	return s.repo.ClearMessages(groupID)
}

func (s *Service) Chat(ctx context.Context, groupID, cliID, userPrompt string) (ChatResult, error) {
	userPrompt = strings.TrimSpace(userPrompt)
	if userPrompt == "" {
		return ChatResult{}, errors.New("prompt is required")
	}
	group, err := s.repo.GetGroupByID(groupID)
	if err != nil {
		return ChatResult{}, err
	}

	// Pull recent history before appending current turn
	history, _ := s.repo.ListMessages(group.ID, 20)

	// Stage authorized files/messages into an isolated read-only temp workspace
	wsDir := filepath.Join(s.workspaceDir, uuid.NewString())
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		return ChatResult{}, err
	}
	defer func() {
		// Restore write bits so RemoveAll succeeds cleanly on all platforms
		_ = filepath.Walk(wsDir, func(p string, info os.FileInfo, walkErr error) error {
			if walkErr == nil {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
		_ = os.RemoveAll(wsDir)
	}()

	var stagedRelPaths []string
	var stagedImageAbsPaths []string

	if normalizeSourceType(group.SourceType) == SourceTelegramGroup {
		if s.tg == nil {
			return ChatResult{}, telegram.ErrNotConnected
		}
		_, exportedPaths, err := s.tg.ExportGroupMessages(ctx, group.TelegramGroupID, wsDir, group.FileFilter, 200, clampMaxFiles(group.MaxFiles))
		if err != nil {
			return ChatResult{}, err
		}
		stagedRelPaths = exportedPaths
		for _, rel := range exportedPaths {
			if isImageFile(rel) {
				if abs, err := platform.SafeJoin(wsDir, rel); err == nil {
					stagedImageAbsPaths = append(stagedImageAbsPaths, abs)
				}
			}
		}
	} else {
		matched, err := s.collectGroupFiles(group)
		if err != nil {
			return ChatResult{}, err
		}
		var totalBytes int64
		for _, f := range matched {
			if len(stagedRelPaths) >= clampMaxFiles(group.MaxFiles) {
				break
			}
			if f.CurrentVersionID == "" {
				continue
			}
			if totalBytes+f.Size > maxStagedBytes && len(stagedRelPaths) > 0 {
				break
			}
			destAbs, err := platform.SafeJoin(wsDir, f.FullPath)
			if err != nil {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(destAbs), 0o700); err != nil {
				continue
			}
			out, err := os.OpenFile(destAbs, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				continue
			}
			_, dlErr := s.filesSvc.DownloadVersion(ctx, group.DriveID, f.CurrentVersionID, out)
			closeErr := out.Close()
			if dlErr != nil || closeErr != nil {
				_ = os.Remove(destAbs)
				continue
			}
			_ = os.Chmod(destAbs, 0o400)
			totalBytes += f.Size
			stagedRelPaths = append(stagedRelPaths, f.FullPath)
			if isImageFile(f.FullPath) {
				stagedImageAbsPaths = append(stagedImageAbsPaths, destAbs)
			}
		}
	}

	fullPrompt := buildAgentPrompt(group, stagedRelPaths, history, userPrompt)
	reply, err := s.runner.Run(ctx, cliID, wsDir, fullPrompt, stagedImageAbsPaths)
	if err != nil {
		return ChatResult{}, err
	}

	now := time.Now().UTC()
	userMsg := ChatMessage{
		ID:          uuid.NewString(),
		GroupID:     group.ID,
		AgentCLI:    cliID,
		Role:        "user",
		Content:     userPrompt,
		StagedFiles: stagedRelPaths,
		CreatedAt:   now,
	}
	assistantMsg := ChatMessage{
		ID:          uuid.NewString(),
		GroupID:     group.ID,
		AgentCLI:    cliID,
		Role:        "assistant",
		Content:     reply,
		StagedFiles: stagedRelPaths,
		CreatedAt:   now.Add(time.Millisecond),
	}
	_ = s.repo.AppendMessage(userMsg)
	_ = s.repo.AppendMessage(assistantMsg)

	return ChatResult{
		UserMessage:      userMsg,
		AssistantMessage: assistantMsg,
		StagedFiles:      stagedRelPaths,
	}, nil
}

func (s *Service) collectGroupFiles(group AccessGroup) ([]files.FileEntry, error) {
	byPath := make(map[string]files.FileEntry)
	prefixes := group.Prefixes
	if len(prefixes) == 0 {
		prefixes = []string{""}
	}
	for _, pref := range prefixes {
		queryPrefix := pref
		if queryPrefix != "" && !strings.HasSuffix(queryPrefix, "/") {
			queryPrefix += "/"
		}
		list, err := s.filesSvc.ListByPrefix(group.DriveID, queryPrefix)
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			if f.IsFolder || f.Trashed {
				continue
			}
			if !matchesFilter(f.FullPath, group.FileFilter) {
				continue
			}
			byPath[f.FullPath] = f
		}
	}
	out := make([]files.FileEntry, 0, len(byPath))
	for _, f := range byPath {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func matchesFilter(fullPath, filter string) bool {
	switch normalizeFilter(filter) {
	case FilterImages:
		return isImageFile(fullPath)
	case FilterDocs:
		return isDocFile(fullPath)
	default:
		return true
	}
}

func isImageFile(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".heic", ".tiff":
		return true
	default:
		return false
	}
}

func isDocFile(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".txt", ".md", ".pdf", ".csv", ".json", ".yaml", ".yml", ".xml", ".html", ".doc", ".docx", ".xls", ".xlsx", ".log":
		return true
	default:
		return false
	}
}

func buildAgentPrompt(group AccessGroup, stagedFiles []string, history []ChatMessage, userPrompt string) string {
	var b strings.Builder
	b.WriteString("You are helping the user analyze files from their TeleDrive access group.\n")
	fmt.Fprintf(&b, "Access Group: %s (filter: %s)\n", group.Name, group.FileFilter)
	b.WriteString("All authorized files have been staged read-only in the current working directory.\n")
	if len(stagedFiles) == 0 {
		b.WriteString("Staged files: (none matched the configured folder prefixes and filter)\n\n")
	} else {
		fmt.Fprintf(&b, "Staged files (%d):\n", len(stagedFiles))
		for _, p := range stagedFiles {
			fmt.Fprintf(&b, "- %s\n", p)
		}
		b.WriteString("\nInspect the relevant files/images in the current working directory directly before answering, and cite exact filenames in your answer.\n\n")
	}

	if len(history) > 0 {
		start := 0
		if len(history) > 6 {
			start = len(history) - 6
		}
		b.WriteString("Recent conversation context:\n")
		for _, m := range history[start:] {
			fmt.Fprintf(&b, "[%s]: %s\n", m.Role, m.Content)
		}
		b.WriteString("\n")
	}

	b.WriteString("User request:\n")
	b.WriteString(userPrompt)
	return b.String()
}
