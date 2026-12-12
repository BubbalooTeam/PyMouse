package settings

import (
	"fmt"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/admin"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/middlewares"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

func SettingsMessage(ctx *telegohandler.Context, update telego.Update) error {
	if update.Message == nil {
		return nil
	}
	chatID := update.Message.Chat.ID
	chat := update.Message.Chat
	l := i18n.Locale(chat)
	text := fmt.Sprintf(l("settings.text"), ctx.Bot().Username())
	showGroup := chat.Type != telego.ChatTypePrivate
	if showGroup {
		if !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l) {
			return nil
		}
	}
	_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{ChatID: telegoutil.ID(chatID), Text: text, ReplyMarkup: menu(l, showGroup), ParseMode: "HTML"})
	return err
}

func SettingsCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}

	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	route, action, ok := parseSettingsCallback(cb.Data)
	if !ok {
		return nil
	}
	if route == "noop" {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
	}

	showGroup := chat.Type != telego.ChatTypePrivate
	if showGroup && isUserSettingsRoute(route) {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.user-private-only"), ShowAlert: true})
	}
	if showGroup {
		if !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l) {
			return nil
		}
	}

	applySettingsAction(route, action, chat.ID, cb.From.ID)
	text, markup := settingsScreen(route, l, ctx.Bot().Username(), showGroup, chat.ID, cb.From.ID)
	if _, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{ChatID: telegoutil.ID(chat.ID), MessageID: cb.Message.GetMessageID(), Text: text, ReplyMarkup: markup, ParseMode: "HTML"}); err != nil {
		if !strings.Contains(err.Error(), "message is not modified") {
			return err
		}
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

func parseSettingsCallback(data string) (route, action string, ok bool) {
	parts := strings.Split(data, "|")
	switch data {
	case "SettingsBack", "SettingsUserBack":
		return "root", "", true
	case "SettingsGroupBack":
		return "root-group", "", true
	}
	if len(parts) < 2 || parts[0] != "settings" {
		return "", "", false
	}
	if len(parts) > 2 {
		action = parts[2]
	}
	if len(parts) > 3 {
		action += "|" + parts[3]
	}
	if parts[1] == "auto-media" && action == "noop" {
		return "noop", "", true
	}
	return parts[1], action, true
}

func isUserSettingsRoute(route string) bool {
	return route == "streaming" || route == "style" || route == "redirects"
}

func applySettingsAction(route, action string, chatID, userID int64) {
	switch {
	case route == "style" && action != "":
		repositories.SetNowListeningStyle(userID, action)
	case route == "redirects" && action == "lfm-lb":
		repositories.ToggleRedirectLastFMToListenBrainz(userID)
	case route == "redirects" && action == "lfm-sf":
		repositories.ToggleRedirectLastFMToStatsFM(userID)
	case route == "auto-media" && action == "toggle":
		defaults := make(map[string]bool)
		for _, media := range middlewares.Media.GetRegistered() {
			defaults[media.Key] = media.DefaultEnabled
		}
		repositories.ToggleChatAutoMedia(chatID, defaults)
	case route == "auto-media" && strings.HasPrefix(action, "media|"):
		key := strings.TrimPrefix(action, "media|")
		if media, ok := middlewares.Media.Get(key); ok {
			repositories.ToggleAutoMediaProvider(chatID, media.Key, media.DefaultEnabled)
		}
	}
}

func settingsScreen(route string, l func(string) string, username string, showGroup bool, chatID, userID int64) (string, *telego.InlineKeyboardMarkup) {
	text := fmt.Sprintf(l("settings.text"), username)
	markup := menu(l, showGroup)

	switch route {
	case "streaming":
		return "<b>" + l("settings.streaming") + "</b>\n\n" + l("settings.streaming-description"), streamingMenu(l)
	case "auto-media":
		return "<b>" + l("settings.auto-media") + "</b>\n\n" + l("settings.auto-media-description"), autoMediaMenu(l, repositories.GetChatSettings(chatID))
	case "style":
		return "<b>" + l("settings.style") + "</b>\n\n" + l("settings.style-description"), styleMenu(l, repositories.GetNowListeningSettings(userID))
	case "redirects":
		return "<b>" + l("settings.integrations") + "</b>\n\n" + l("settings.integrations-description"), redirects(l, repositories.GetMiscSettings(userID))
	default:
		return text, markup
	}
}
