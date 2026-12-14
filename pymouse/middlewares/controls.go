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
	ParentKey      string
	DefaultEnabled bool
}
type ControlMiddleware struct {
	mu      sync.RWMutex
	entries map[string]ControlEntry
}

var Control = &ControlMiddleware{entries: map[string]ControlEntry{}}

type controlSubmodulesOption struct {
	items []string
}

func (m *ControlMiddleware) WithSubmodules(items ...string) controlSubmodulesOption {
	return controlSubmodulesOption{items: items}
}

func (m *ControlMiddleware) RegisterModule(module, name string, defaultEnabled bool, options ...any) {
	key := Slug(module)
	if key == "" {
		return
	}
	m.mu.Lock()
	entry := m.entries[key]
	entry.Key, entry.Name, entry.DefaultEnabled = key, name, defaultEnabled
	m.entries[key] = entry
	m.mu.Unlock()
	for _, option := range options {
		if submodules, ok := option.(controlSubmodulesOption); ok {
			for _, submodule := range submodules.items {
				m.RegisterSubmodule(module, submodule, submodule, true)
			}
		}
	}
}

func (m *ControlMiddleware) RegisterFeature(module, feature, name string) {
	m.register(module, feature, name, "resource", true)
}

// RegisterSubmodule adds a disableable child group to a module. Commands and
// resources registered under it inherit the submodule's enabled state.
func (m *ControlMiddleware) RegisterSubmodule(module, submodule, name string, defaultEnabled bool) {
	m.register(module, submodule, name, "submodule", defaultEnabled)
}

func (m *ControlMiddleware) RegisterCommand(module, command, name string, defaultEnabled bool) {
	command = strings.TrimPrefix(strings.TrimSpace(command), "/")
	command = strings.ToLower(strings.SplitN(command, "@", 2)[0])
	m.register(module, command, name, "command", defaultEnabled)
}

func (m *ControlMiddleware) RegisterSubmoduleCommand(module, submodule, command, name string, defaultEnabled bool) {
	command = strings.TrimPrefix(strings.TrimSpace(command), "/")
	command = strings.ToLower(strings.SplitN(command, "@", 2)[0])
	m.registerUnder(module, submodule, command, name, "command", defaultEnabled)
}

func (m *ControlMiddleware) RegisterSubmoduleResource(module, submodule, resource, name string, defaultEnabled bool) {
	m.registerUnder(module, submodule, resource, name, "resource", defaultEnabled)
}

func (m *ControlMiddleware) RegisterResource(module, resource, name string, defaultEnabled bool) {
	m.register(module, resource, name, "resource", defaultEnabled)
}

func (m *ControlMiddleware) register(module, feature, name, kind string, defaultEnabled bool) {
	m.registerUnder(module, "", feature, name, kind, defaultEnabled)
}

func (m *ControlMiddleware) registerUnder(module, parent, feature, name, kind string, defaultEnabled bool) {
	moduleKey, featureKey := Slug(module), Slug(feature)
	parentKey := Slug(parent)
	if moduleKey == "" || featureKey == "" {
		return
	}
	if parentKey != "" {
		featureKey = parentKey + "." + featureKey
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
	entry.Features = append(entry.Features, ControlFeature{Key: featureKey, Name: name, Kind: kind, ParentKey: parentKey, DefaultEnabled: defaultEnabled})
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
				candidateCommand := candidate.Key
				if i := strings.LastIndex(candidateCommand, "."); i >= 0 {
					candidateCommand = candidateCommand[i+1:]
				}
				if candidate.Kind == "command" && candidateCommand == command && !m.IsEnabled(msg.Chat.ID, entry.Key, candidate.Key) {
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
	moduleDefault := true
	featureKey := Slug(feature)
	for _, entry := range m.GetRegistered() {
		if entry.Key == moduleKey {
			moduleDefault = entry.DefaultEnabled
			break
		}
	}
	if !repositories.IsBotFeatureEnabled(chatID, moduleKey, "", moduleDefault, true) {
		return false
	}
	if featureKey == "" {
		return true
	}
	parts := strings.Split(featureKey, ".")
	for i := range parts {
		key := strings.Join(parts[:i+1], ".")
		defaultEnabled := true
		for _, entry := range m.GetRegistered() {
			if entry.Key != moduleKey {
				continue
			}
			for _, item := range entry.Features {
				if item.Key == key {
					defaultEnabled = item.DefaultEnabled
					break
				}
			}
			break
		}
		if !repositories.IsBotFeatureEnabled(chatID, moduleKey, key, true, defaultEnabled) {
			return false
		}
	}
	return true
}
