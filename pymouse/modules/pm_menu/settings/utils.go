package settings

import (
	"fmt"
	"pymouse/pymouse/database/models"
	"pymouse/pymouse/middlewares"

	"github.com/mymmrac/telego"
)

func menu(l func(string) string, showGroup bool, ownerID int64) *telego.InlineKeyboardMarkup {
	userCallback := "settings|user"
	if showGroup {
		userCallback = "settings|user-group"
	}
	userCallback = bindOwner(userCallback, ownerID)
	rows := [][]telego.InlineKeyboardButton{
		{{Text: l("settings.user-config"), CallbackData: userCallback}},
	}
	if showGroup {
		rows = append(rows, []telego.InlineKeyboardButton{{Text: l("settings.group-config"), CallbackData: "settings|group"}})
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func groupMenu(l func(string) string) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: l("buttons.change-language"), CallbackData: "LangMenu|SettingsGroupBack|LangMenu"}},
		{{Text: l("settings.auto-media"), CallbackData: "settings|auto-media"}},
		{{Text: l("buttons.back"), CallbackData: "settings|root-group"}},
	}}
}

func autoMediaMenu(l func(string) string, settings models.ChatSettings) *telego.InlineKeyboardMarkup {
	active := settings.AutoMediaEnabled
	autoMediaCheck := " [❌️]"
	if active {
		autoMediaCheck = " [✅️]"
	}
	rows := [][]telego.InlineKeyboardButton{
		{
			{Text: l("settings.auto-media"), CallbackData: "settings|auto-media|noop"},
			{Text: autoMediaCheck, CallbackData: "settings|auto-media|toggle"},
		},
	}
	for _, media := range middlewares.Media.GetRegistered() {
		status := " [❌️]"
		callback := "settings|auto-media|noop"
		if active {
			enabled, configured := settings.AutoMedia[media.Key]
			if !configured {
				enabled = media.DefaultEnabled
			}
			status = " [❌️]"
			callback = "settings|auto-media|media|" + media.Key
			if enabled {
				status = " [✅️]"
			}
		}
		rows = append(rows, []telego.InlineKeyboardButton{
			{Text: l(media.LabelI18n), CallbackData: "settings|auto-media|noop"},
			{Text: status, CallbackData: callback},
		})
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "settings|group"}})
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func bindOwner(callback string, ownerID int64) string {
	return fmt.Sprintf("%s|owner:%d", callback, ownerID)
}

func userMenu(l func(string) string, inGroup bool, ownerID int64) *telego.InlineKeyboardMarkup {
	back := "settings|root"
	rows := make([][]telego.InlineKeyboardButton, 0, 4)
	if !inGroup {
		rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.change-language"), CallbackData: "LangMenu|SettingsUserBack|LangMenu"}})
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("settings.streaming"), CallbackData: bindOwner("settings|streaming", ownerID)}})
	if inGroup {
		back = bindOwner("settings|root-group", ownerID)
	} else {
		back = bindOwner(back, ownerID)
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: back}})
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func streamingMenu(l func(string) string) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: l("settings.style"), CallbackData: "settings|style"}},
		{{Text: l("settings.integrations"), CallbackData: "settings|redirects"}},
		{{Text: l("buttons.back"), CallbackData: "settings|user"}},
	}}
}

func redirects(l func(string) string, settings models.MiscSettings) *telego.InlineKeyboardMarkup {
	left := "🔴"
	if settings.RedirectLastFMToListenBrainz {
		left = "🟢"
	}
	right := "🔴"
	if settings.RedirectLastFMToStatsFM {
		right = "🟢"
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: left + " " + l("settings.redirect-lt-lb"), CallbackData: "settings|redirects|lfm-lb"}},
		{{Text: right + " " + l("settings.redirect-lt-sf"), CallbackData: "settings|redirects|lfm-sf"}},
		{{Text: l("buttons.back"), CallbackData: "settings|streaming"}},
	}}
}

func styleMenu(l func(string) string, settings models.NowListeningSettings) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: l("settings.styles.new") + selected(settings.Style, "new"), CallbackData: "settings|style|new"}},
		{{Text: l("settings.styles.new-2") + selected(settings.Style, "new-2"), CallbackData: "settings|style|new-2"}},
		{{Text: l("settings.styles.old") + selected(settings.Style, "old"), CallbackData: "settings|style|old"}},
		{{Text: l("buttons.back"), CallbackData: "settings|streaming"}},
	}}
}

func nowListening(l func(string) string, settings models.NowListeningSettings, showGroup bool) *telego.InlineKeyboardMarkup {
	style, back := "settings|style", "settings|streaming"
	if showGroup {
		style, back = "settings|style-group", "settings|streaming-group"
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: fmt.Sprintf(l("settings.style-name"), formatStyleName(settings.Style)), CallbackData: style}},
		{{Text: l("buttons.back"), CallbackData: back}},
	}}
}

func styles(l func(string) string, settings models.NowListeningSettings, showGroup bool) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: l("settings.styles.new") + selected(settings.Style, "new"), CallbackData: "settings|style|new"}},
		{{Text: l("settings.styles.new-2") + selected(settings.Style, "new-2"), CallbackData: "settings|style|new-2"}},
		{{Text: l("settings.styles.old") + selected(settings.Style, "old"), CallbackData: "settings|style|old"}},
		{{Text: l("buttons.back"), CallbackData: "settings|streaming"}},
	}}
}

func formatStyleName(style string) string {
	switch style {
	case "new-2":
		return "New-2"
	case "old":
		return "Old"
	default:
		return "New"
	}
}

func selected(current, value string) string {
	if current == value {
		return " ✓"
	}
	return ""
}
