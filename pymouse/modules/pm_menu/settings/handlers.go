package settings

import (
	"pymouse/pymouse/database/models"
	"pymouse/pymouse/database/repositories"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

const settingsText = `Hello! My name is qqqcriolo, I am a multifunctional bot created to help you with various tasks and provide entertainment for your group! Take a look at the modules below to get an idea of some things I can help you with.

Main commands:
- /start - Checks if the bot is active and working, also provides menu options.
- /help - Provides information about the bot's modules and how to use them.
- /lang - Allows you to change the bot's language to your desired language.

All commands can be used with: ! or / as a prefix

Settings`

func menu(settings models.NowListeningSettings) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: "Modules", CallbackData: "settings|modules"}},
		{{Text: "🌐 Language", CallbackData: "LangMenu|SettingsBack|LangMenu"}},
	}}
}

func modules(settings models.NowListeningSettings) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: "Now Listening", CallbackData: "settings|now-listening"}},
		{{Text: "Misc", CallbackData: "settings|misc"}},
		{{Text: "‹ Back", CallbackData: "settings|root"}},
	}}
}

func misc(settings models.MiscSettings) *telego.InlineKeyboardMarkup {
	left := "🔴"
	if settings.RedirectLastFMToListenBrainz {
		left = "🟢"
	}
	right := "🔴"
	if settings.RedirectLastFMToStatsFM {
		right = "🟢"
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: left + " Redirect LT Calls to LB", CallbackData: "settings|misc|lfm-lb"}},
		{{Text: right + " Redirect LT Calls to SF", CallbackData: "settings|misc|lfm-sf"}},
		{{Text: "‹ Back", CallbackData: "settings|modules"}},
	}}
}

func nowListening(settings models.NowListeningSettings) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: "Style: " + formatStyleName(settings.Style), CallbackData: "settings|style"}},
		{{Text: "‹ Back", CallbackData: "settings|modules"}},
	}}
}

func styles(settings models.NowListeningSettings) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: "New" + selected(settings.Style, "new"), CallbackData: "settings|style|new"}},
		{{Text: "New-2" + selected(settings.Style, "new-2"), CallbackData: "settings|style|new-2"}},
		{{Text: "Old" + selected(settings.Style, "old"), CallbackData: "settings|style|old"}},
		{{Text: "‹ Back", CallbackData: "settings|now-listening"}},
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

func SettingsMessage(ctx *telegohandler.Context, update telego.Update) error {
	chatID := update.Message.Chat.ID
	settings := repositories.GetNowListeningSettings(update.Message.From.ID)
	_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{ChatID: telegoutil.ID(chatID), Text: settingsText, ReplyMarkup: menu(settings)})
	return err
}

func SettingsCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	settings := repositories.GetNowListeningSettings(cb.From.ID)
	miscSettings := repositories.GetMiscSettings(cb.From.ID)
	parts := split(cb.Data)
	if len(parts) >= 3 && parts[1] == "style" {
		settings = repositories.SetNowListeningStyle(cb.From.ID, parts[2])
	}
	if len(parts) >= 3 && parts[1] == "misc" && parts[2] == "lfm-lb" {
		miscSettings = repositories.ToggleRedirectLastFMToListenBrainz(cb.From.ID)
	}
	if len(parts) >= 3 && parts[1] == "misc" && parts[2] == "lfm-sf" {
		miscSettings = repositories.ToggleRedirectLastFMToStatsFM(cb.From.ID)
	}
	markup := menu(settings)
	text := settingsText
	if len(parts) >= 2 && parts[1] == "modules" {
		text, markup = "Modules", modules(settings)
	}
	if len(parts) >= 2 && parts[1] == "now-listening" {
		text, markup = "Now Listening", nowListening(settings)
	}
	if len(parts) >= 2 && parts[1] == "style" {
		text, markup = "Style", styles(settings)
	}
	if len(parts) >= 2 && parts[1] == "misc" {
		text, markup = "Misc", misc(miscSettings)
	}
	if _, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{ChatID: telegoutil.ID(cb.Message.GetChat().ID), MessageID: cb.Message.GetMessageID(), Text: text, ReplyMarkup: markup}); err != nil {
		if !strings.Contains(err.Error(), "message is not modified") {
			return err
		}
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

func split(value string) []string { return strings.Split(value, "|") }
