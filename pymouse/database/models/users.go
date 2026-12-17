package models

type UsersInformations struct {
	UserID       int64                    `bson:"user_id,omitempty" json:"user_id,omitempty"`
	UserName     string                   `bson:"username" json:"username" default:"nil"`
	FirstName    string                   `bson:"first_name" json:"first_name" default:"nil"`
	Language     string                   `bson:"language" json:"language" default:"en_us"`
	Away         AwayInformations         `bson:"away,omitempty" json:"away,omitempty"`
	ListenBrainz ListenBrainzInformations `bson:"listenbrainz,omitempty" json:"listenbrainz,omitempty"`
	LastFM       LastFMInformations       `bson:"lastfm,omitempty" json:"lastfm,omitempty"`
	StatsFM      StatsFMInformations      `bson:"statsfm,omitempty" json:"statsfm,omitempty"`
	Settings     UserSettings             `bson:"settings,omitempty" json:"settings,omitempty"`
	Stickers     StickersInformations     `bson:"stickers,omitempty" json:"stickers,omitempty"`
}

type StickersInformations struct {
	Packs []StickerPack `bson:"packs,omitempty" json:"packs,omitempty"`
}

// StickerPack is one sticker set a user built with /steal or /stealpack.
type StickerPack struct {
	Title     string `bson:"pack_title" json:"pack_title"`
	PackIndex int    `bson:"pack_index" json:"pack_index"`
	PackID    string `bson:"pack_name" json:"pack_name"`
	PackType  string `bson:"pack_type" json:"pack_type"`
	IsDefault bool   `bson:"isDefault" json:"isDefault"`
}

type UserSettings struct {
	NowListening NowListeningSettings `bson:"now_listening,omitempty" json:"now_listening,omitempty"`
	Misc         MiscSettings         `bson:"misc,omitempty" json:"misc,omitempty"`
	Weather      WeatherSettings      `bson:"weather,omitempty" json:"weather,omitempty"`
	// Experiments holds the user's overrides for the experiments registered
	// in helpers/experiments (experiment key -> value; 0 = disabled).
	Experiments map[string]int `bson:"experiments,omitempty" json:"experiments,omitempty"`
}

type NowListeningSettings struct {
	Style string `bson:"style" json:"style"`
}

type WeatherSettings struct {
	CivilDefense     bool   `bson:"civil_defense" json:"civil_defense"`
	SaveLastLocation bool   `bson:"save_last_location" json:"save_last_location"`
	Style            string `bson:"style" json:"style"`
	LastLocation     string `bson:"last_location" json:"last_location"`
}

type MiscSettings struct {
	RedirectLastFMToListenBrainz bool `bson:"redirect_lastfm_to_listenbrainz" json:"redirect_lastfm_to_listenbrainz"`
	RedirectLastFMToStatsFM      bool `bson:"redirect_lastfm_to_statsfm" json:"redirect_lastfm_to_statsfm"`
}
