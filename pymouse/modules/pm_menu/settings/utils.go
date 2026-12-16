package settings

import (
	"pymouse/pymouse/database/models"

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
	}, {
		{Text: l("settings.weather"), CallbackData: "WeatherConfigMenu"},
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

func weatherMenu(l func(string) string, settings models.WeatherSettings, showCivilDefense bool) *telego.InlineKeyboardMarkup {
	statusFor := map[bool]string{true: "✅️", false: "❌️"}
	rows := [][]telego.InlineKeyboardButton{}
	if showCivilDefense {
		rows = append(rows, []telego.InlineKeyboardButton{{Text: statusFor[settings.CivilDefense] + " " + l("settings.weather-civil-defense"), CallbackData: "WeatherConfig|civil-defense"}})
	}
	rows = append(rows,
		[]telego.InlineKeyboardButton{{Text: statusFor[settings.SaveLastLocation] + " " + l("settings.weather-save-location"), CallbackData: "WeatherConfig|save-location"}},
		[]telego.InlineKeyboardButton{{Text: l("settings.weather-card-style") + ": " + weatherStyleName(l, settings.Style), CallbackData: "WeatherConfig|styles"}},
		[]telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "SettingsMenu"}},
	)
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func weatherStylesMenu(l func(string) string, style string) *telego.InlineKeyboardMarkup {
	styles := []struct {
		name  string
		value string
	}{
		{l("settings.weather-styles.redesign"), "redesign"},
		{l("settings.weather-styles.classic"), "classic"},
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(styles)+1)
	for _, item := range styles {
		text := item.name
		if style == item.value {
			text += " [✓]"
		}
		rows = append(rows, []telego.InlineKeyboardButton{{Text: text, CallbackData: "WeatherConfig|styles|" + item.value}})
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "WeatherConfigMenu"}})
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func weatherStyleName(l func(string) string, style string) string {
	if style == "classic" {
		return l("settings.weather-styles.classic")
	}
	return l("settings.weather-styles.redesign")
}
