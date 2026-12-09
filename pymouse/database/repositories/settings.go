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
