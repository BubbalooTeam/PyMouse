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
	items []any
}

type controlSubmoduleOption struct {
	name           string
	options        []any
	defaultEnabled bool
}

type controlResourceOption struct {
	name           string
	defaultEnabled bool
}

type controlItemsOption struct {
	kind  string
	items []string
}

// WithSubmodules declares module groups. Nested groups can be built with
// Submodule and can contain more groups, commands, or resources.
func (m *ControlMiddleware) WithSubmodules(items ...any) controlSubmodulesOption {
	return controlSubmodulesOption{items: items}
}

// Submodule describes a group and its children for RegisterModule options.
func (m *ControlMiddleware) Submodule(name string, options ...any) controlSubmoduleOption {
	item := controlSubmoduleOption{name: name, defaultEnabled: true}
	for _, option := range options {
		if defaultEnabled, ok := option.(bool); ok {
			item.defaultEnabled = defaultEnabled
			continue
		}
		item.options = append(item.options, option)
	}
	return item
}

// Resource describes a resource under a Submodule, with its own default state.
func (m *ControlMiddleware) Resource(name string, defaultEnabled bool) controlResourceOption {
	return controlResourceOption{name: name, defaultEnabled: defaultEnabled}
}

func (m *ControlMiddleware) WithCommands(items ...string) controlItemsOption {
	return controlItemsOption{kind: "command", items: items}
}

func (m *ControlMiddleware) WithResources(items ...string) controlItemsOption {
	return controlItemsOption{kind: "resource", items: items}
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
		m.registerOption(module, "", option)
	}
}

func (m *ControlMiddleware) registerOption(module, parent string, option any) {
	switch item := option.(type) {
	case controlSubmodulesOption:
		for _, child := range item.items {
			m.registerOption(module, parent, child)
		}
	case string:
		m.registerUnder(module, parent, item, item, "submodule", true)
	case controlSubmoduleOption:
		key := Slug(item.name)
		if parent != "" {
			key = Slug(parent) + "." + key
		}
		m.registerUnder(module, parent, item.name, item.name, "submodule", item.defaultEnabled)
		for _, child := range item.options {
			m.registerOption(module, key, child)
		}
	case controlResourceOption:
		m.registerUnder(module, parent, item.name, item.name, "resource", item.defaultEnabled)
	case controlItemsOption:
		for _, name := range item.items {
			if item.kind == "command" {
				command := strings.TrimPrefix(strings.TrimSpace(name), "/")
				command = strings.ToLower(strings.SplitN(command, "@", 2)[0])
				m.registerUnder(module, parent, "/"+command, "/"+command, "command", true)
			} else {
				m.registerUnder(module, parent, name, name, "resource", true)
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
	m.RegisterSubmodulePath(module, "", submodule, name, defaultEnabled)
}

// RegisterSubmodulePath registers a group under any existing parent path,
// such as "media.video.youtube".
func (m *ControlMiddleware) RegisterSubmodulePath(module, parentPath, submodule, name string, defaultEnabled bool) {
	m.registerUnder(module, parentPath, submodule, name, "submodule", defaultEnabled)
}

func (m *ControlMiddleware) RegisterCommand(module, command, name string, defaultEnabled bool) {
	command = strings.TrimPrefix(strings.TrimSpace(command), "/")
	command = strings.ToLower(strings.SplitN(command, "@", 2)[0])
	m.register(module, "/"+command, name, "command", defaultEnabled)
}

// RegisterSubmoduleCommand registers a command under a parent path at any
// depth, for example "media.video.youtube".
func (m *ControlMiddleware) RegisterSubmoduleCommand(module, submodule, command, name string, defaultEnabled bool) {
	command = strings.TrimPrefix(strings.TrimSpace(command), "/")
	command = strings.ToLower(strings.SplitN(command, "@", 2)[0])
	m.registerUnder(module, submodule, "/"+command, name, "command", defaultEnabled)
}

// RegisterSubmoduleResource registers a resource under a parent path at any
// depth.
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
				candidateCommand = strings.TrimPrefix(candidateCommand, "/")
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
	registered := m.GetRegistered()
	for _, entry := range registered {
		if entry.Key == moduleKey {
			moduleDefault = entry.DefaultEnabled
			for _, item := range entry.Features {
				if item.Kind == "command" && commandPathWithoutSlash(item.Key) == featureKey {
					featureKey = item.Key
					break
				}
			}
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
		for _, entry := range registered {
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

func commandPathWithoutSlash(path string) string {
	lastDot := strings.LastIndex(path, ".")
	if lastDot < 0 {
		return strings.TrimPrefix(path, "/")
	}
	return path[:lastDot+1] + strings.TrimPrefix(path[lastDot+1:], "/")
}
