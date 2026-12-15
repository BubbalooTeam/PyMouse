package middlewares

import (
	"sort"
	"strings"
	"sync"
)

type MediaEntry struct {
	Key            string
	Name           string
	DefaultEnabled bool
}

type MediaMiddleware struct {
	mu      sync.RWMutex
	entries map[string]MediaEntry
}

var Media = NewMedia()

func NewMedia() *MediaMiddleware {
	return &MediaMiddleware{entries: make(map[string]MediaEntry)}
}

func (m *MediaMiddleware) Register(key, name string, defaultEnabled bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(name) == "" {
		name = key
	}
	m.entries[key] = MediaEntry{Key: key, Name: name, DefaultEnabled: defaultEnabled}
}

func (m *MediaMiddleware) Get(key string) (MediaEntry, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, ok := m.entries[strings.ToLower(strings.TrimSpace(key))]
	return entry, ok
}

func (m *MediaMiddleware) GetRegistered() []MediaEntry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entries := make([]MediaEntry, 0, len(m.entries))
	for _, entry := range m.entries {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	return entries
}
