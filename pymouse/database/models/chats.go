package models

type ChatsInformations struct {
	ChatID    int64        `bson:"chat_id,omitempty" json:"chat_id,omitempty"`
	Username  string       `bson:"username" json:"username" default:"nil"`
	ChatTitle string       `bson:"chat_title" json:"chat_title" default:"nil"`
	Language  string       `bson:"language" json:"language" default:"en_us"`
	Settings  ChatSettings `bson:"settings,omitempty" json:"settings,omitempty"`
}

type ChatSettings struct {
	AutoMediaEnabled *bool           `bson:"auto-media-enabled,omitempty" json:"auto-media-enabled,omitempty"`
	AutoMedia        map[string]bool `bson:"auto-media,omitempty" json:"auto-media,omitempty"`
	BotFeatures      map[string]any  `bson:"bot-features,omitempty" json:"bot-features,omitempty"`
	BigBenTimezone   string          `bson:"bigben-timezone,omitempty" json:"bigben-timezone,omitempty"`
}
