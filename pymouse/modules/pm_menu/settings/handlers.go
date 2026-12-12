package settings

import (
	"fmt"
	"strings"

	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/admin"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/middlewares"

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

func SettingsRootCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	showGroup := chat.Type != telego.ChatTypePrivate
	if showGroup && !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l) {
		return nil
	}
	text := fmt.Sprintf(l("settings.text"), ctx.Bot().Username())
	if _, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      telegoutil.ID(chat.ID),
		MessageID:   cb.Message.GetMessageID(),
		Text:        text,
		ReplyMarkup: menu(l, showGroup),
		ParseMode:   "HTML",
	}); err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return err
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

func SettingsStreamingCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if chat.Type != telego.ChatTypePrivate {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.user-private-only"), ShowAlert: true})
	}
	text := "<b>" + l("settings.streaming") + "</b>\n\n" + l("settings.streaming-description")
	markup := &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: l("settings.style"), CallbackData: "settings|style"}},
		{{Text: l("settings.integrations"), CallbackData: "settings|redirects"}},
		{{Text: l("buttons.back"), CallbackData: "settings|root"}},
	}}
	if _, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      telegoutil.ID(chat.ID),
		MessageID:   cb.Message.GetMessageID(),
		Text:        text,
		ReplyMarkup: markup,
		ParseMode:   "HTML",
	}); err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return err
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

func SettingsAutoMediaCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if chat.Type != telego.ChatTypePrivate && !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l) {
		return nil
	}
	parts := strings.Split(cb.Data, "|")
	action := ""
	if len(parts) > 2 {
		action = parts[2]
	}
	if action == "noop" {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
	}
	if action == "media" && len(parts) > 3 {
		action += "|" + parts[3]
	}
	chatID := chat.ID
	switch {
	case action == "toggle":
		defaults := make(map[string]bool)
		for _, media := range middlewares.Media.GetRegistered() {
			defaults[media.Key] = media.DefaultEnabled
		}
		repositories.ToggleChatAutoMedia(chatID, defaults)
	case strings.HasPrefix(action, "media|"):
		key := strings.TrimPrefix(action, "media|")
		if media, ok := middlewares.Media.Get(key); ok {
			repositories.ToggleAutoMediaProvider(chatID, media.Key, media.DefaultEnabled)
		}
	}
	chatSettings := repositories.GetChatSettings(chatID)
	active := chatSettings.AutoMediaEnabled == nil || *chatSettings.AutoMediaEnabled
	rows := make([][]telego.InlineKeyboardButton, 0, len(middlewares.Media.GetRegistered())+2)
	statusFor := map[bool]string{true: "✅️", false: "❌️"}
	rows = append(rows, []telego.InlineKeyboardButton{
		{Text: l("buttons.auto-media"), CallbackData: "settings|auto-media|noop"},
		{Text: statusFor[active], CallbackData: "settings|auto-media|toggle"},
	})

	for _, media := range middlewares.Media.GetRegistered() {
		enabled, configured := chatSettings.AutoMedia[media.Key]
		if !configured {
			enabled = media.DefaultEnabled
		}
		callback := "settings|auto-media|media|" + media.Key
		if !active {
			callback = "settings|auto-media|noop"
		}
		rows = append(rows, []telego.InlineKeyboardButton{
			{Text: media.Name, CallbackData: "settings|auto-media|noop"},
			{Text: statusFor[enabled && active], CallbackData: callback},
		})
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "settings|root-group"}})
	markup := &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
	text := "<b>" + l("settings.auto-media") + "</b>\n\n" + l("settings.auto-media-description")
	if _, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      telegoutil.ID(chatID),
		MessageID:   cb.Message.GetMessageID(),
		Text:        text,
		ReplyMarkup: markup,
		ParseMode:   "HTML",
	}); err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return err
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

func SettingsStyleCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if chat.Type != telego.ChatTypePrivate {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.user-private-only"), ShowAlert: true})
	}
	parts := strings.Split(cb.Data, "|")
	if len(parts) > 2 && parts[2] != "" {
		repositories.SetNowListeningStyle(cb.From.ID, parts[2])
	}
	settings := repositories.GetNowListeningSettings(cb.From.ID)
	styles := []struct {
		name  string
		value string
	}{
		{l("settings.styles.new"), "new"},
		{l("settings.styles.new-2"), "new-2"},
		{l("settings.styles.old"), "old"},
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(styles)+1)
	for _, style := range styles {
		text := style.name
		if settings.Style == style.value {
			text += " ✓"
		}
		rows = append(rows, []telego.InlineKeyboardButton{{Text: text, CallbackData: "settings|style|" + style.value}})
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "settings|streaming"}})
	markup := &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
	text := "<b>" + l("settings.style") + "</b>\n\n" + l("settings.style-description")
	if _, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      telegoutil.ID(chat.ID),
		MessageID:   cb.Message.GetMessageID(),
		Text:        text,
		ReplyMarkup: markup,
		ParseMode:   "HTML",
	}); err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return err
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

func SettingsRedirectsCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if chat.Type != telego.ChatTypePrivate {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.user-private-only"), ShowAlert: true})
	}
	parts := strings.Split(cb.Data, "|")
	if len(parts) > 2 {
		switch parts[2] {
		case "lfm-lb":
			repositories.ToggleRedirectLastFMToListenBrainz(cb.From.ID)
		case "lfm-sf":
			repositories.ToggleRedirectLastFMToStatsFM(cb.From.ID)
		}
	}
	miscSettings := repositories.GetMiscSettings(cb.From.ID)
	left := "🔴"
	if miscSettings.RedirectLastFMToListenBrainz {
		left = "🟢"
	}
	right := "🔴"
	if miscSettings.RedirectLastFMToStatsFM {
		right = "🟢"
	}
	markup := &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{{Text: left + " " + l("settings.redirect-lt-lb"), CallbackData: "settings|redirects|lfm-lb"}},
		{{Text: right + " " + l("settings.redirect-lt-sf"), CallbackData: "settings|redirects|lfm-sf"}},
		{{Text: l("buttons.back"), CallbackData: "settings|streaming"}},
	}}
	text := "<b>" + l("settings.integrations") + "</b>\n\n" + l("settings.integrations-description")
	if _, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      telegoutil.ID(chat.ID),
		MessageID:   cb.Message.GetMessageID(),
		Text:        text,
		ReplyMarkup: markup,
		ParseMode:   "HTML",
	}); err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return err
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}
