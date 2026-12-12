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
		text += l("settings.admin-text")
	}
	_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{ChatID: telegoutil.ID(chatID), Text: text, ReplyMarkup: menu(l, showGroup, update.Message.From.ID), ParseMode: "HTML"})
	return err
}

func SettingsCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	parts := strings.Split(cb.Data, "|")
	if len(parts) == 1 && parts[0] == "SettingsBack" {
		parts = []string{"settings", "root"}
	} else if len(parts) == 1 && parts[0] == "SettingsGroupBack" {
		parts = []string{"settings", "group"}
	} else if len(parts) == 1 && parts[0] == "SettingsUserBack" {
		parts = []string{"settings", "user"}
	}
	if len(parts) < 2 {
		return nil
	}
	ownerID := int64(0)
	if len(parts) >= 3 && strings.HasPrefix(parts[len(parts)-1], "owner:") {
		_, _ = fmt.Sscanf(parts[len(parts)-1], "owner:%d", &ownerID)
		parts = parts[:len(parts)-1]
	}
	if ownerID != 0 && cb.From.ID != ownerID {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.user-settings-owner-only"), ShowAlert: true})
	}
	if len(parts) >= 3 && parts[1] == "auto-media" && parts[2] == "noop" {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
	}
	route := parts[1]
	if chat.Type != telego.ChatTypePrivate && (route == "user" || route == "user-group" || route == "streaming" || route == "style" || route == "redirects" || route == "now-listening") {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.user-private-only"), ShowAlert: true})
	}
	showGroup := chat.Type != telego.ChatTypePrivate && (strings.HasSuffix(route, "-group") || route == "root-group" || route == "group" || route == "group-options" || route == "auto-media")
	if strings.HasSuffix(route, "-group") && route != "root-group" {
		parts[1] = strings.TrimSuffix(route, "-group")
	}
	if chat.Type != telego.ChatTypePrivate && showGroup {
		if !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l) {
			return nil
		}
	}
	settings := repositories.GetNowListeningSettings(cb.From.ID)
	miscSettings := repositories.GetMiscSettings(cb.From.ID)
	chatSettings := repositories.GetChatSettings(chat.ID)
	if len(parts) >= 3 && parts[1] == "style" {
		settings = repositories.SetNowListeningStyle(cb.From.ID, parts[2])
	}
	if len(parts) >= 3 && parts[1] == "redirects" && parts[2] == "lfm-lb" {
		miscSettings = repositories.ToggleRedirectLastFMToListenBrainz(cb.From.ID)
	}
	if len(parts) >= 3 && parts[1] == "redirects" && parts[2] == "lfm-sf" {
		miscSettings = repositories.ToggleRedirectLastFMToStatsFM(cb.From.ID)
	}
	if len(parts) >= 3 && parts[1] == "auto-media" && parts[2] == "toggle" {
		defaults := make(map[string]bool)
		for _, media := range middlewares.Media.GetRegistered() {
			defaults[media.Key] = media.DefaultEnabled
		}
		chatSettings = repositories.ToggleChatAutoMedia(chat.ID, defaults)
	}
	if len(parts) >= 4 && parts[1] == "auto-media" && parts[2] == "media" {
		if media, ok := middlewares.Media.Get(parts[3]); ok {
			chatSettings = repositories.ToggleAutoMediaProvider(chat.ID, media.Key, media.DefaultEnabled)
		}
	}
	menuOwnerID := ownerID
	if menuOwnerID == 0 {
		menuOwnerID = cb.From.ID
	}
	markup := menu(l, showGroup, menuOwnerID)
	text := fmt.Sprintf(l("settings.text"), ctx.Bot().Username())
	if showGroup {
		text += l("settings.admin-text")
	}
	if len(parts) >= 2 && (parts[1] == "root" || parts[1] == "root-group") {
		// Root settings page.
	} else if len(parts) >= 2 && (parts[1] == "user" || parts[1] == "user-group") {
		text, markup = "<b>"+l("settings.user-settings")+"</b>\n\n"+l("settings.user-description"), userMenu(l, chat.Type != telego.ChatTypePrivate, menuOwnerID)
	} else if len(parts) >= 2 && parts[1] == "streaming" {
		text, markup = l("settings.streaming"), streamingMenu(l)
	} else if len(parts) >= 2 && parts[1] == "group" {
		text, markup = "<b>"+l("settings.group-settings")+"</b>\n\n"+l("settings.group-description"), groupMenu(l)
	} else if len(parts) >= 2 && parts[1] == "auto-media" {
		text, markup = "<b>"+l("settings.auto-media")+"</b>\n\n"+l("settings.auto-media-description"), autoMediaMenu(l, chatSettings)
	}
	if len(parts) >= 2 && parts[1] == "now-listening" {
		text, markup = l("settings.now-listening"), nowListening(l, settings, showGroup)
	}
	if len(parts) >= 2 && parts[1] == "style" {
		text, markup = "<b>"+l("settings.style")+"</b>\n\n"+l("settings.style-description"), styleMenu(l, settings)
	}
	if len(parts) >= 2 && parts[1] == "redirects" {
		text, markup = "<b>"+l("settings.integrations")+"</b>\n\n"+l("settings.integrations-description"), redirects(l, miscSettings)
	}
	if len(parts) >= 2 && parts[1] == "group-options" {
		text, markup = "<b>"+l("settings.group-settings")+"</b>\n\n"+l("settings.group-description"), groupMenu(l)
	}
	if _, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{ChatID: telegoutil.ID(chat.ID), MessageID: cb.Message.GetMessageID(), Text: text, ReplyMarkup: markup, ParseMode: "HTML"}); err != nil {
		if !strings.Contains(err.Error(), "message is not modified") {
			return err
		}
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}
