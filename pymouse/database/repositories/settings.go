package repositories

import (
	"context"
	"pymouse/pymouse/database"
	"pymouse/pymouse/database/models"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
)

const (
	DefaultCardStyle        = "new"
	DefaultWeatherCardStyle = "redesign"
)

func GetNowListeningSettings(userID int64) models.NowListeningSettings {
	ui := FindUser(userID, "")
	settings := models.NowListeningSettings{Style: DefaultCardStyle}
	if ui == nil {
		return settings
	}
	settings = ui.Settings.NowListening
	if settings.Style == "" {
		settings.Style = DefaultCardStyle
	}
	return settings
}

func SetNowListeningSettings(userID int64, settings models.NowListeningSettings) {
	if settings.Style != "new" && settings.Style != "new-2" && settings.Style != "old" {
		settings.Style = DefaultCardStyle
	}
	users := database.NewMongoCollection("users")
	users.UpdateOne(bson.M{"user_id": userID}, bson.M{
		"settings.now_listening.style": settings.Style,
	})
}

func SetNowListeningStyle(userID int64, style string) models.NowListeningSettings {
	settings := GetNowListeningSettings(userID)
	settings.Style = style
	SetNowListeningSettings(userID, settings)
	return settings
}

func GetMiscSettings(userID int64) models.MiscSettings {
	ui := FindUser(userID, "")
	if ui == nil {
		return models.MiscSettings{}
	}
	settings := ui.Settings.Misc
	return settings
}

// GetWeatherSettings returns the user's weather preferences, normalizing an
// empty/unknown card style to the redesigned layout.
func GetWeatherSettings(userID int64) models.WeatherSettings {
	settings := models.WeatherSettings{Style: DefaultWeatherCardStyle}
	ui := FindUser(userID, "")
	if ui == nil {
		return settings
	}
	settings = ui.Settings.Weather
	if settings.Style != "classic" {
		settings.Style = DefaultWeatherCardStyle
	}
	return settings
}

func SetWeatherSettings(userID int64, settings models.WeatherSettings) {
	if settings.Style != "classic" {
		settings.Style = DefaultWeatherCardStyle
	}
	users := database.NewMongoCollection("users")
	users.UpdateOne(bson.M{"user_id": userID}, bson.M{
		"settings.weather": settings,
	})
}

func ToggleWeatherCivilDefense(userID int64) models.WeatherSettings {
	settings := GetWeatherSettings(userID)
	settings.CivilDefense = !settings.CivilDefense
	SetWeatherSettings(userID, settings)
	return settings
}

func ToggleWeatherSaveLastLocation(userID int64) models.WeatherSettings {
	settings := GetWeatherSettings(userID)
	settings.SaveLastLocation = !settings.SaveLastLocation
	SetWeatherSettings(userID, settings)
	return settings
}

func SetWeatherCardStyle(userID int64, style string) models.WeatherSettings {
	settings := GetWeatherSettings(userID)
	settings.Style = style
	SetWeatherSettings(userID, settings)
	return settings
}

// SetWeatherLastLocation persists the last searched location when the user
// opted in to "save last location".
func SetWeatherLastLocation(userID int64, location string) {
	users := database.NewMongoCollection("users")
	users.UpdateOne(bson.M{"user_id": userID}, bson.M{
		"settings.weather.last_location": location,
	})
}

func IsAutoMediaEnabled(chatID int64, media string, defaultEnabled, isPrivate bool) bool {
	if isPrivate {
		return true
	}
	chat := FindChat(chatID)
	if chat == nil {
		return defaultEnabled
	}
	if chat.Settings.AutoMediaEnabled != nil && !*chat.Settings.AutoMediaEnabled {
		return false
	}
	if chat.Settings.AutoMedia == nil {
		return defaultEnabled
	}
	enabled, configured := chat.Settings.AutoMedia[media]
	if !configured {
		return defaultEnabled
	}
	return enabled
}

func ToggleChatAutoMedia(chatID int64, defaults map[string]bool) models.ChatSettings {
	settings := GetChatSettings(chatID)
	if settings.AutoMedia == nil {
		settings.AutoMedia = copyMediaSettings(defaults)
	}
	enabled := true
	if settings.AutoMediaEnabled != nil {
		enabled = *settings.AutoMediaEnabled
	}
	enabled = !enabled
	settings.AutoMediaEnabled = &enabled
	database.NewMongoCollection("chats").UpdateOne(bson.M{"chat_id": chatID}, bson.M{
		"settings.auto-media-enabled": enabled,
		"settings.auto-media":         settings.AutoMedia,
	})
	return settings
}

func ToggleAutoMediaProvider(chatID int64, media string, defaultEnabled bool) models.ChatSettings {
	settings := GetChatSettings(chatID)
	if settings.AutoMediaEnabled != nil && !*settings.AutoMediaEnabled {
		return settings
	}
	if settings.AutoMedia == nil {
		settings.AutoMedia = map[string]bool{}
	}
	current, configured := settings.AutoMedia[media]
	if !configured {
		current = defaultEnabled
	}
	settings.AutoMedia[media] = !current
	database.NewMongoCollection("chats").UpdateOne(bson.M{"chat_id": chatID}, bson.M{
		"settings.auto-media": settings.AutoMedia,
	})
	return settings
}

func SetAutoMediaProviderEnabled(chatID int64, media string, enabled bool) {
	settings := GetChatSettings(chatID)
	if settings.AutoMedia == nil {
		settings.AutoMedia = map[string]bool{}
	}
	if current, configured := settings.AutoMedia[media]; configured && current == enabled {
		return
	}
	settings.AutoMedia[media] = enabled
	database.NewMongoCollection("chats").UpdateOne(bson.M{"chat_id": chatID}, bson.M{
		"settings.auto-media": settings.AutoMedia,
	})
}

func copyMediaSettings(settings map[string]bool) map[string]bool {
	copy := make(map[string]bool, len(settings))
	for media, enabled := range settings {
		copy[media] = enabled
	}
	return copy
}

func GetChatSettings(chatID int64) models.ChatSettings {
	chat := FindChat(chatID)
	if chat == nil {
		return models.ChatSettings{}
	}
	return chat.Settings
}

func IsBotFeatureEnabled(chatID int64, module, feature string, moduleDefault, featureDefault bool) bool {
	if !GetBotFeatureEnabled(chatID, module, moduleDefault) {
		return false
	}
	if feature == "" {
		return true
	}
	parts := strings.Split(feature, ".")
	for i := range parts {
		defaultEnabled := true
		if i == len(parts)-1 {
			defaultEnabled = featureDefault
		}
		if !GetBotFeatureEnabled(chatID, module+"."+strings.Join(parts[:i+1], "."), defaultEnabled) {
			return false
		}
	}
	return true
}

func GetBotFeatureEnabled(chatID int64, key string, defaultEnabled bool) bool {
	settings := GetChatSettings(chatID)
	if value, ok := botFeatureValue(settings.BotFeatures, strings.Split(key, ".")); ok {
		if enabled, isBool := value.(bool); isBool {
			return enabled
		}
		if object, isObject := botFeatureObject(value); isObject {
			if enabled, isBool := object["enabled"].(bool); isBool {
				return enabled
			}
			return defaultEnabled
		}
	}
	if value, ok := settings.BotFeatures[key].(bool); ok {
		return value
	}
	if legacyKey := legacyBotFeatureKey(key); legacyKey != key {
		if value, ok := settings.BotFeatures[legacyKey].(bool); ok {
			return value
		}
	}
	return defaultEnabled
}

func ToggleBotFeature(chatID int64, key string, defaultEnabled bool, group ...bool) {
	if key == "" {
		return
	}
	settings := GetChatSettings(chatID)
	if settings.BotFeatures == nil {
		settings.BotFeatures = map[string]any{}
	}
	isGroup := !strings.HasPrefix(key[strings.LastIndex(key, ".")+1:], "/")
	if len(group) > 0 {
		isGroup = group[0]
	}
	current := GetBotFeatureEnabled(chatID, key, defaultEnabled)
	parts := strings.Split(key, ".")
	parent := settings.BotFeatures
	for _, part := range parts[:len(parts)-1] {
		parent = ensureBotFeatureObject(parent, part)
	}
	last := parts[len(parts)-1]
	if isGroup {
		object := ensureBotFeatureObject(parent, last)
		object["enabled"] = !current
	} else {
		parent[last] = !current
	}
	if legacyKey := legacyBotFeatureKey(key); legacyKey != key {
		delete(settings.BotFeatures, legacyKey)
	}
	database.NewMongoCollection("chats").UpdateOne(bson.M{"chat_id": chatID}, bson.M{"settings.bot-features": settings.BotFeatures})
}

func SetBotFeatureEnabled(chatID int64, key string, enabled bool, defaultEnabled bool, group ...bool) {
	if GetBotFeatureEnabled(chatID, key, defaultEnabled) == enabled {
		return
	}
	ToggleBotFeature(chatID, key, defaultEnabled, group...)
}

func botFeatureValue(features map[string]any, path []string) (any, bool) {
	var value any = features
	for _, part := range path {
		object, ok := botFeatureObject(value)
		if !ok {
			return nil, false
		}
		value, ok = object[part]
		if !ok {
			return nil, false
		}
	}
	return value, true
}

func botFeatureObject(value any) (map[string]any, bool) {
	switch object := value.(type) {
	case map[string]any:
		return object, true
	case bson.M:
		return map[string]any(object), true
	case bson.D:
		result := make(map[string]any, len(object))
		for _, element := range object {
			result[element.Key] = element.Value
		}
		return result, true
	default:
		return nil, false
	}
}

func ensureBotFeatureObject(parent map[string]any, key string) map[string]any {
	if object, ok := botFeatureObject(parent[key]); ok {
		parent[key] = object
		return object
	}
	object := map[string]any{}
	if enabled, ok := parent[key].(bool); ok {
		object["enabled"] = enabled
	}
	parent[key] = object
	return object
}

func legacyBotFeatureKey(key string) string {
	lastDot := strings.LastIndex(key, ".")
	if lastDot < 0 {
		return strings.TrimPrefix(key, "/")
	}
	return key[:lastDot+1] + strings.TrimPrefix(key[lastDot+1:], "/")
}

func ToggleRedirectLastFMToListenBrainz(userID int64) models.MiscSettings {
	settings := GetMiscSettings(userID)
	settings.RedirectLastFMToListenBrainz = !settings.RedirectLastFMToListenBrainz
	if settings.RedirectLastFMToListenBrainz {
		settings.RedirectLastFMToStatsFM = false
	}
	setMiscSettings(userID, settings)
	return settings
}

func ToggleRedirectLastFMToStatsFM(userID int64) models.MiscSettings {
	settings := GetMiscSettings(userID)
	settings.RedirectLastFMToStatsFM = !settings.RedirectLastFMToStatsFM
	if settings.RedirectLastFMToStatsFM {
		settings.RedirectLastFMToListenBrainz = false
	}
	setMiscSettings(userID, settings)
	return settings
}

func setMiscSettings(userID int64, settings models.MiscSettings) {
	database.NewMongoCollection("users").UpdateOne(bson.M{"user_id": userID}, bson.M{
		"settings.misc.redirect_lastfm_to_listenbrainz": settings.RedirectLastFMToListenBrainz,
		"settings.misc.redirect_lastfm_to_statsfm":      settings.RedirectLastFMToStatsFM,
	})
}

// GetUserExperiment returns the value the user set for an experiment and
// whether they set one at all (unset means "use the experiment's default").
func GetUserExperiment(userID int64, key string) (int, bool) {
	ui := FindUser(userID, "")
	if ui == nil || ui.Settings.Experiments == nil {
		return 0, false
	}
	value, ok := ui.Settings.Experiments[key]
	return value, ok
}

// SetUserExperiment stores the user's value for an experiment in their user
// document (settings.experiments.<key>).
func SetUserExperiment(userID int64, key string, value int) error {
	users := database.NewMongoCollection("users")
	return users.UpdateOne(bson.M{"user_id": userID}, bson.M{
		"settings.experiments." + key: value,
	})
}

// ResetUserExperiment removes the user's value for one experiment, so its
// default applies again.
func ResetUserExperiment(userID int64, key string) error {
	return unsetUserField(userID, "settings.experiments."+key)
}

// ResetUserExperiments removes all of the user's experiment values.
func ResetUserExperiments(userID int64) error {
	return unsetUserField(userID, "settings.experiments")
}

func unsetUserField(userID int64, field string) error {
	users := database.NewMongoCollection("users")
	_, err := users.Collection.UpdateOne(context.Background(), bson.M{"user_id": userID}, bson.M{
		"$unset": bson.M{field: ""},
	})
	return err
}
