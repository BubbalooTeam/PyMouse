package settings

import (
	"github.com/mymmrac/telego"
)

func menu(l func(string) string, showGroup bool) *telego.InlineKeyboardMarkup {
	if showGroup {
		return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
			{{Text: l("buttons.change-language"), CallbackData: "LangMenu|SettingsMenu|LangMenu"}},
			{{Text: l("buttons.auto-media"), CallbackData: "MediaConfigMenu"}},
			{{Text: l("settings.disable-enable"), CallbackData: "DisableAbleMenu$"}},
		}}
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{{
		{Text: l("buttons.change-language"), CallbackData: "LangMenu|SettingsMenu|LangMenu"},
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
			text += "[✓] "
		}
		rows = append(rows, []telego.InlineKeyboardButton{{Text: text, CallbackData: "StreamingConfig|styles|" + item.value}})
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "SettingsMenu"}})
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func streamingRedirectsMenu(l func(string) string, lastFMToListenBrainz, lastFMToStatsFM bool) *telego.InlineKeyboardMarkup {
	listenbrainz, stats_fm := "🔴", "🔴"
	if lastFMToListenBrainz {
		listenbrainz = "🟢"
	}
	if lastFMToStatsFM {
		stats_fm = "🟢"
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: listenbrainz + " " + l("settings.redirect-lt-lb"), CallbackData: "StreamingConfig|redirect|lfm-lb"}},
		{{Text: stats_fm + " " + l("settings.redirect-lt-sf"), CallbackData: "StreamingConfig|redirect|lfm-sf"}},
		{{Text: l("buttons.back"), CallbackData: "SettingsMenu"}},
	}}
}
