package settings

import (
	"github.com/mymmrac/telego"
)

func menu(l func(string) string, showGroup bool) *telego.InlineKeyboardMarkup {
	if showGroup {
		return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
			{{Text: l("buttons.change-language"), CallbackData: "LangMenu|SettingsGroupBack|LangMenu"}},
			{{Text: l("buttons.auto-media"), CallbackData: "settings|auto-media"}},
		}}
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{{
		{Text: l("buttons.change-language"), CallbackData: "LangMenu|SettingsUserBack|LangMenu"},
	}, {
		{Text: l("buttons.music-settings"), CallbackData: "settings|streaming"},
	}}}
}
