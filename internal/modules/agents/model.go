package agents

import "time"

const (
	FilterAll    = "all"
	FilterImages = "images"
	FilterDocs   = "docs"

	SourceDrive         = "drive"
	SourceTelegramGroup = "telegram_group"
)

type AccessGroup struct {
	ID                 string    `json:"id"`
	DriveID            string    `json:"driveId"`
	Name               string    `json:"name"`
	SourceType         string    `json:"sourceType"`
	TelegramGroupID    string    `json:"telegramGroupId,omitempty"`
	TelegramGroupTitle string    `json:"telegramGroupTitle,omitempty"`
	Prefixes           []string  `json:"prefixes"`
	FileFilter         string    `json:"fileFilter"`
	MaxFiles           int       `json:"maxFiles"`
	CreatedAt          time.Time `json:"createdAt"`
}

type DetectedCLI struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	BinaryPath string `json:"binaryPath,omitempty"`
	Available  bool   `json:"available"`
}

type ChatMessage struct {
	ID          string    `json:"id"`
	GroupID     string    `json:"groupId"`
	AgentCLI    string    `json:"agentCli"`
	Role        string    `json:"role"`
	Content     string    `json:"content"`
	StagedFiles []string  `json:"stagedFiles,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

type ChatResult struct {
	UserMessage      ChatMessage `json:"userMessage"`
	AssistantMessage ChatMessage `json:"assistantMessage"`
	StagedFiles      []string    `json:"stagedFiles"`
}
