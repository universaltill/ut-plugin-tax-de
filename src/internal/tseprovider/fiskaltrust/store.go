package fiskaltrust

import "sync"

// FailedModeKey is the NON-secret storage key holding the RFC 3339 time the
// adapter first saw fiskaltrust in failed mode. Cleared by an ok zero receipt.
const FailedModeKey = "ft.failed_mode_since"

// Store is the non-secret key/value store the wiring maps to the plugin's
// storage_get/storage_set. Never put the access token in it.
type Store interface {
	Get(key string) (string, bool)
	Set(key, value string)
	Delete(key string)
}

// MemStore is an in-memory Store (default and tests).
type MemStore struct {
	mu sync.Mutex
	m  map[string]string
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore { return &MemStore{m: map[string]string{}} }

func (s *MemStore) Get(k string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok
}

func (s *MemStore) Set(k, v string) { s.mu.Lock(); s.m[k] = v; s.mu.Unlock() }

func (s *MemStore) Delete(k string) { s.mu.Lock(); delete(s.m, k); s.mu.Unlock() }
