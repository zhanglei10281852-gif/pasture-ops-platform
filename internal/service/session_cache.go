package service

import (
	"sync"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

type sessionCache struct {
	mu      sync.RWMutex
	entries map[string]domain.Principal
}

func newSessionCache() *sessionCache {
	return &sessionCache{entries: make(map[string]domain.Principal)}
}

func (c *sessionCache) get(token string) (domain.Principal, bool) {
	c.mu.RLock()
	principal, ok := c.entries[token]
	c.mu.RUnlock()
	return principal, ok
}

func (c *sessionCache) put(token string, principal domain.Principal) {
	c.mu.Lock()
	c.entries[token] = principal
	c.mu.Unlock()
}
