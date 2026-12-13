package settings

import (
	"github.com/mymmrac/telego"
)

func menu(l func(string) string, showGroup bool) *telego.InlineKeyboardMarkup {
	if showGroup {
		return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
			{{Text: l("buttons.change-language"), CallbackData: "LangMenu|SettingsGroupBack|LangMenu"}},
			{{Text: l("buttons.auto-media"), CallbackData: "MediaConfigMenu"}},
		}}
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{{
		{Text: l("buttons.change-language"), CallbackData: "LangMenu|SettingsUserBack|LangMenu"},
	}, {
		{Text: l("buttons.music-settings"), CallbackData: "StreamingConfigMenu"},
	}}}
}

func streamingStylesMenu(l func(string) string, style string) *telego.InlineKeyboardMarkup {
	styles := []struct {
		name  string
		value string
	}{
		{l("settings.styles.new"), "new"},
		{l("settings.styles.new-2"), "new-2"},
		{l("settings.styles.old"), "old"},
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(styles)+1)
	for _, item := range styles {
		text := item.name
		if style == item.value {
			text += " ✓"
		}
		rows = append(rows, []telego.InlineKeyboardButton{{Text: text, CallbackData: "StreamingConfig|styles|" + item.value}})
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "StreamingConfigMenu"}})
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func streamingRedirectsMenu(l func(string) string, lastFMToListenBrainz, lastFMToStatsFM bool) *telego.InlineKeyboardMarkup {
	left, right := "🔴", "🔴"
	if lastFMToListenBrainz {
		left = "🟢"
	}
	if lastFMToStatsFM {
		right = "🟢"
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: left + " " + l("settings.redirect-lt-lb"), CallbackData: "StreamingConfig|redirect|lfm-lb"}},
		{{Text: right + " " + l("settings.redirect-lt-sf"), CallbackData: "StreamingConfig|redirect|lfm-sf"}},
		{{Text: l("buttons.back"), CallbackData: "StreamingConfigMenu"}},
	}}
}
