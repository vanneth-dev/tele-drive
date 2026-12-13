package auth

import "localdrive/internal/telegram"

type StatusResponse struct {
	Authenticated bool                `json:"authenticated"`
	Telegram      telegram.AuthStatus `json:"telegram"`
	CSRFToken     string              `json:"csrfToken,omitempty"`
	OS            string              `json:"os"`
	StopGuide     string              `json:"stopGuide"`
	SessionNotice string              `json:"sessionNotice"`
}
