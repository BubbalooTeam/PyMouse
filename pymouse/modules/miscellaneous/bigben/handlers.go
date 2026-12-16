package bigben

import (
	"strings"
	"time"

	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/admin"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/middlewares"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

const defaultBigBenTimezone = "America/Sao_Paulo"

func BigBenHandler(ctx *telegohandler.Context, update telego.Update) error {
	if update.Message == nil {
		return nil
	}

	chat := update.Message.Chat
	l := i18n.Locale(chat)
	if chat.Type == telego.ChatTypePrivate {
		return nil
	}
	if !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l) {
		return nil
	}

	return renderBigBenMenu(ctx, update, chat.ID, l, false)
}

func BigBenMenuCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}

	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if chat.Type == telego.ChatTypePrivate {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("chat-type.checkers.only-groups"),
			ShowAlert:       true,
		})
	}
	if !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l) {
		return nil
	}

	parts := strings.Split(cb.Data, "|")
	if len(parts) < 2 {
		return nil
	}

	switch parts[1] {
	case "toggle":
		repositories.ToggleBotFeature(chat.ID, "miscellaneous.bigben", false, false)
	case "timezone":
		if len(parts) >= 3 {
			timezone := strings.TrimSpace(parts[2])
			if _, err := time.LoadLocation(timezone); err == nil {
				_ = repositories.SetChatBigBenTimezone(chat.ID, timezone)
			}
		}
	case "reset":
		_ = repositories.SetChatBigBenTimezone(chat.ID, defaultBigBenTimezone)
	}

	if err := ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID}); err != nil {
		return err
	}
	return renderBigBenMenu(ctx, update, chat.ID, l, true)
}

func renderBigBenMenu(ctx *telegohandler.Context, update telego.Update, chatID int64, l func(string) string, isCallback bool) error {
	enabled := middlewares.Control.IsEnabled(chatID, "miscellaneous", "bigben")
	timezone := repositories.GetChatBigBenTimezone(chatID)
	if timezone == "" {
		timezone = defaultBigBenTimezone
	}

	statusIcon := "❌️"
	statusText := l("bigben.disabled")
	if enabled {
		statusIcon = "✅️"
		statusText = l("bigben.enabled")
	}

	text := strings.ReplaceAll(l("bigben.status"), "%enabled%", statusText)
	text = strings.ReplaceAll(text, "%s", timezone)
	markup := &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
		{
			{Text: l("bigben.activate"), CallbackData: "BigBenMenu|noop"},
			{Text: statusIcon, CallbackData: "BigBenMenu|toggle"},
		},
		{{Text: l("bigben.timezone-title") + ": " + timezone, CallbackData: "BigBenMenu|noop"}},
		{
			{Text: "São Paulo", CallbackData: "BigBenMenu|timezone|America/Sao_Paulo"},
			{Text: "UTC", CallbackData: "BigBenMenu|timezone|UTC"},
		},
		{
			{Text: "New York", CallbackData: "BigBenMenu|timezone|America/New_York"},
			{Text: "London", CallbackData: "BigBenMenu|timezone|Europe/London"},
		},
		{
			{Text: "Tokyo", CallbackData: "BigBenMenu|timezone|Asia/Tokyo"},
			{Text: l("bigben.reset-timezone"), CallbackData: "BigBenMenu|reset"},
		},
	}}

	if isCallback {
		cb := update.CallbackQuery
		_, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(chatID), MessageID: cb.Message.GetMessageID(), Text: text,
			ReplyMarkup: markup, ParseMode: "HTML",
		})
		if err != nil && !strings.Contains(err.Error(), "message is not modified") {
			return err
		}
		return nil
	}

	_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID: telegoutil.ID(chatID), Text: text, ReplyMarkup: markup,
		ParseMode: "HTML",
	})
	return err
}
