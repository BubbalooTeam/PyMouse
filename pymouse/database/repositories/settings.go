package repositories

import (
	"pymouse/pymouse/database"
	"pymouse/pymouse/database/models"

	"go.mongodb.org/mongo-driver/bson"
)

const DefaultCardStyle = "new"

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
	settings := GetChatSettings(chatID)
	if enabled, ok := settings.BotFeatures[module]; ok && !enabled {
		return false
	} else if !ok && !moduleDefault {
		return false
	}
	if feature == "" {
		return true
	}
	if enabled, ok := settings.BotFeatures[module+"."+feature]; ok {
		return enabled
	}
	return featureDefault
}

func ToggleBotFeature(chatID int64, key string, defaultEnabled bool) {
	settings := GetChatSettings(chatID)
	if settings.BotFeatures == nil {
		settings.BotFeatures = map[string]bool{}
	}
	current, configured := settings.BotFeatures[key]
	if !configured {
		current = defaultEnabled
	}
	settings.BotFeatures[key] = !current
	database.NewMongoCollection("chats").UpdateOne(bson.M{"chat_id": chatID}, bson.M{"settings.bot-features": settings.BotFeatures})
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
