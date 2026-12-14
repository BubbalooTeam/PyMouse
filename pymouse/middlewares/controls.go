package middlewares

import (
	"sort"
	"strings"
	"sync"

	"pymouse/pymouse/database/repositories"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
)

type ControlEntry struct {
	Key, Name      string
	DefaultEnabled bool
	Features       []ControlFeature
}
type ControlFeature struct {
	Key, Name      string
	Kind           string
	DefaultEnabled bool
}
type ControlMiddleware struct {
	mu      sync.RWMutex
	entries map[string]ControlEntry
}

var Control = &ControlMiddleware{entries: map[string]ControlEntry{}}

func (m *ControlMiddleware) RegisterModule(module, name string, defaultEnabled bool) {
	key := Slug(module)
	if key == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.entries[key]
	entry.Key, entry.Name, entry.DefaultEnabled = key, name, defaultEnabled
	m.entries[key] = entry
}

func (m *ControlMiddleware) RegisterFeature(module, feature, name string) {
	m.register(module, feature, name, "resource", true)
}

func (m *ControlMiddleware) RegisterCommand(module, command, name string, defaultEnabled bool) {
	command = strings.TrimPrefix(strings.TrimSpace(command), "/")
	command = strings.ToLower(strings.SplitN(command, "@", 2)[0])
	m.register(module, command, name, "command", defaultEnabled)
}

func (m *ControlMiddleware) RegisterResource(module, resource, name string, defaultEnabled bool) {
	m.register(module, resource, name, "resource", defaultEnabled)
}

func (m *ControlMiddleware) register(module, feature, name, kind string, defaultEnabled bool) {
	moduleKey, featureKey := Slug(module), Slug(feature)
	if moduleKey == "" || featureKey == "" {
		return
	}
	if strings.TrimSpace(name) == "" {
		name = feature
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.entries[moduleKey]
	entry.Key = moduleKey
	if entry.Name == "" {
		entry.Name = module
	}
	for _, item := range entry.Features {
		if item.Key == featureKey {
			return
		}
	}
	entry.Features = append(entry.Features, ControlFeature{Key: featureKey, Name: name, Kind: kind, DefaultEnabled: defaultEnabled})
	m.entries[moduleKey] = entry
}

func (m *ControlMiddleware) Handle(group *telegohandler.BotHandler, module, feature, name string, handler telegohandler.Handler, predicates ...telegohandler.Predicate) {
	m.RegisterFeature(module, feature, name)
	group.Handle(func(ctx *telegohandler.Context, update telego.Update) error {
		chatID := int64(0)
		if update.Message != nil {
			chatID = update.Message.Chat.ID
		}
		if update.CallbackQuery != nil && update.CallbackQuery.Message != nil {
			chatID = update.CallbackQuery.Message.GetChat().ID
		}
		if chatID != 0 && !m.IsEnabled(chatID, module, feature) {
			return nil
		}
		return handler(ctx, update)
	}, predicates...)
}

func (m *ControlMiddleware) GetRegistered() []ControlEntry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entries := make([]ControlEntry, 0, len(m.entries))
	for _, entry := range m.entries {
		entry.Features = append([]ControlFeature(nil), entry.Features...)
		sort.Slice(entry.Features, func(i, j int) bool {
			return strings.ToLower(entry.Features[i].Name) < strings.ToLower(entry.Features[j].Name)
		})
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries
}

func (m *ControlMiddleware) Handler(ctx *telegohandler.Context, update telego.Update) error {
	msg := update.Message
	if msg == nil || msg.Chat.Type == telego.ChatTypePrivate {
		return ctx.Next(update)
	}
	for _, entity := range msg.Entities {
		if entity.Type != "bot_command" || entity.Offset != 0 || entity.Length > len(msg.Text) {
			continue
		}
		command := strings.TrimPrefix(msg.Text[:entity.Length], "/")
		command = strings.ToLower(strings.SplitN(command, "@", 2)[0])
		for _, entry := range m.GetRegistered() {
			for _, candidate := range entry.Features {
				if candidate.Key == command && !m.IsEnabled(msg.Chat.ID, entry.Key, command) {
					return nil
				}
			}
		}
		break
	}
	return ctx.Next(update)
}

func (m *ControlMiddleware) IsEnabled(chatID int64, module, feature string) bool {
	moduleKey := Slug(module)
	moduleDefault, featureDefault := true, true
	for _, entry := range m.GetRegistered() {
		if entry.Key == moduleKey {
			moduleDefault = entry.DefaultEnabled
			for _, item := range entry.Features {
				if item.Key == Slug(feature) {
					featureDefault = item.DefaultEnabled
					break
				}
			}
			break
		}
	}
	return repositories.IsBotFeatureEnabled(chatID, moduleKey, Slug(feature), moduleDefault, featureDefault)
}
