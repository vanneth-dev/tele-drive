package transfers

import (
	"sort"
	"sync"
)

type Repository struct {
	mu    sync.RWMutex
	items map[string]Transfer
}

func NewRepository() *Repository {
	return &Repository{items: make(map[string]Transfer)}
}

func (r *Repository) Upsert(t Transfer) {
	r.mu.Lock()
	r.items[t.ID] = t
	r.mu.Unlock()
}

func (r *Repository) List() []Transfer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Transfer, 0, len(r.items))
	for _, t := range r.items {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}
