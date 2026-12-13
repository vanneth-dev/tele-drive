package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"sync"
)

type Repository struct {
	mu             sync.RWMutex
	bootstrapToken string
	sessionToken   string
	csrfToken      string
}

func NewRepository() *Repository {
	return &Repository{
		bootstrapToken: randomHex(24),
		sessionToken:   randomHex(24),
		csrfToken:      randomHex(24),
	}
}

func (r *Repository) BootstrapToken() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.bootstrapToken
}

func (r *Repository) SessionToken() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sessionToken
}

func (r *Repository) CSRFToken() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.csrfToken
}

func (r *Repository) VerifyBootstrapToken(candidate string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return subtle.ConstantTimeCompare([]byte(r.bootstrapToken), []byte(candidate)) == 1
}

func (r *Repository) VerifySessionToken(candidate string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return subtle.ConstantTimeCompare([]byte(r.sessionToken), []byte(candidate)) == 1
}

func (r *Repository) VerifyCSRFToken(candidate string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return subtle.ConstantTimeCompare([]byte(r.csrfToken), []byte(candidate)) == 1
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
