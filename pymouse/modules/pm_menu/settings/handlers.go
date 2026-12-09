package settings

import (
	"fmt"
	"pymouse/pymouse/database/models"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/i18n"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

type localeFunc func(string) string

func menu(l localeFunc) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: l("settings.modules"), CallbackData: "settings|modules"}},
		{{Text: l("buttons.language"), CallbackData: "LangMenu|SettingsBack|LangMenu"}},
	}}
}

func modules(l localeFunc) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: l("settings.now-listening"), CallbackData: "settings|now-listening"}},
		{{Text: l("settings.misc"), CallbackData: "settings|misc"}},
		{{Text: l("settings.back"), CallbackData: "settings|root"}},
	}}
}

func misc(l localeFunc, settings models.MiscSettings) *telego.InlineKeyboardMarkup {
	left := "🔴"
	if settings.RedirectLastFMToListenBrainz {
		left = "🟢"
	}
	right := "🔴"
	if settings.RedirectLastFMToStatsFM {
		right = "🟢"
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: left + " " + l("settings.redirect-lt-lb"), CallbackData: "settings|misc|lfm-lb"}},
		{{Text: right + " " + l("settings.redirect-lt-sf"), CallbackData: "settings|misc|lfm-sf"}},
		{{Text: l("settings.back"), CallbackData: "settings|modules"}},
	}}
}

func nowListening(l localeFunc, settings models.NowListeningSettings) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: fmt.Sprintf(l("settings.style-name"), formatStyleName(l, settings.Style)), CallbackData: "settings|style"}},
		{{Text: l("settings.back"), CallbackData: "settings|modules"}},
	}}
}

func styles(l localeFunc, settings models.NowListeningSettings) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: formatStyleName(l, "new") + selected(settings.Style, "new"), CallbackData: "settings|style|new"}},
		{{Text: formatStyleName(l, "new-2") + selected(settings.Style, "new-2"), CallbackData: "settings|style|new-2"}},
		{{Text: formatStyleName(l, "old") + selected(settings.Style, "old"), CallbackData: "settings|style|old"}},
		{{Text: l("settings.back"), CallbackData: "settings|now-listening"}},
	}}
}

func formatStyleName(l localeFunc, style string) string {
	switch style {
	case "new-2":
		return l("settings.styles.new-2")
	case "old":
		return l("settings.styles.old")
	default:
		return l("settings.styles.new")
	}
}

func selected(current, value string) string {
	if current == value {
		return " ✓"
	}
	return ""
}

func SettingsMessage(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	chat := msg.Chat
	l := i18n.Locale(chat)

	botUser, err := bot.GetMe(ctx)
	if err != nil {
		logrus.Error("Failed to retrieve bot information.")
		return nil
	}

	text := fmt.Sprintf(l("settings.text"), botUser.FirstName)
	_, err = bot.SendMessage(ctx, &telego.SendMessageParams{ChatID: telegoutil.ID(chat.ID), Text: text, ReplyMarkup: menu(l)})
	return err
}

func SettingsCallback(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	cb := update.CallbackQuery
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)

	botUser, err := bot.GetMe(ctx)
	if err != nil {
		logrus.Error("Failed to retrieve bot information.")
		return nil
	}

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
	markup := menu(l)
	text := fmt.Sprintf(l("settings.text"), botUser.FirstName)
	if len(parts) >= 2 && parts[1] == "modules" {
		text, markup = l("settings.modules"), modules(l)
	}
	if len(parts) >= 2 && parts[1] == "now-listening" {
		text, markup = l("settings.now-listening"), nowListening(l, settings)
	}
	if len(parts) >= 2 && parts[1] == "style" {
		text, markup = l("settings.style"), styles(l, settings)
	}
	if len(parts) >= 2 && parts[1] == "misc" {
		text, markup = l("settings.misc"), misc(l, miscSettings)
	}
	if _, err := bot.EditMessageText(ctx, &telego.EditMessageTextParams{ChatID: telegoutil.ID(chat.ID), MessageID: cb.Message.GetMessageID(), Text: text, ReplyMarkup: markup}); err != nil {
		if !strings.Contains(err.Error(), "message is not modified") {
			return err
		}
	}
	return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

func split(value string) []string { return strings.Split(value, "|") }
