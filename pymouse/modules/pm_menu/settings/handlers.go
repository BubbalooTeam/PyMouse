package settings

import (
	"fmt"
	"html"
	"strings"

	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/admin"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/telegram"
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
	text := fmt.Sprintf(l("settings.text"), html.EscapeString(telegram.BotDisplayName(ctx)))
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
	text := fmt.Sprintf(l("settings.text"), html.EscapeString(telegram.BotDisplayName(ctx)))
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

func StreamingConfigMenu(ctx *telegohandler.Context, update telego.Update) error {
	return renderStreamingConfig(ctx, update)
}

func StreamingConfigButtonCallback(ctx *telegohandler.Context, update telego.Update) error {
	if update.CallbackQuery == nil {
		return nil
	}

	parts := strings.Split(update.CallbackQuery.Data, "|")
	if len(parts) < 2 {
		return nil
	}

	switch parts[1] {
	case "styles":
		return renderStreamingStyles(ctx, update)
	case "redirect":
		return renderStreamingRedirects(ctx, update)
	default:
		return nil
	}
}

func renderStreamingConfig(ctx *telegohandler.Context, update telego.Update) error {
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
		{{Text: l("settings.style"), CallbackData: "StreamingConfig|styles"}},
		{{Text: l("settings.integrations"), CallbackData: "StreamingConfig|redirect"}},
		{{Text: l("buttons.back"), CallbackData: "SettingsMenu"}},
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

func MediaConfigMenu(ctx *telegohandler.Context, update telego.Update) error {
	return renderMediaConfig(ctx, update, false)
}

func MediaConfigButtonCallback(ctx *telegohandler.Context, update telego.Update) error {
	return renderMediaConfig(ctx, update, true)
}

// DisableAbleMenu displays the module list and the individual features registered
// by each module Loader. Callback path: DisableAbleMenu$<module>[.<feature>].
func DisableAbleMenu(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if chat.Type == telego.ChatTypePrivate || !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l, false) {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.admin-only"), ShowAlert: true})
	}

	path := strings.TrimPrefix(cb.Data, "DisableAbleMenu$")
	registered := middlewares.Control.GetRegistered()
	var rows [][]telego.InlineKeyboardButton
	text := "<b>" + l("settings.disable-enable") + "</b>\n\n" + l("settings.disable-enable-description")

	if path == "" {
		rows = disableableModuleRows(registered, chat.ID)
	} else if strings.HasPrefix(path, "toggle.") {
		key := strings.TrimPrefix(path, "toggle.")
		parent := ""
		if strings.Contains(key, ".") {
			parts := strings.SplitN(key, ".", 2)
			for _, module := range registered {
				if module.Key == parts[0] {
					for _, feature := range module.Features {
						if feature.Key == parts[1] {
							repositories.ToggleBotFeature(chat.ID, key, feature.DefaultEnabled, feature.Kind == "submodule")
							parent = feature.ParentKey
							if feature.Kind == "submodule" {
								for _, child := range module.Features {
									if child.ParentKey == feature.Key {
										parent = feature.Key
										break
									}
								}
							} else {
								parent = feature.ParentKey
							}
							break
						}
					}
					break
				}
			}
		} else {
			for _, module := range registered {
				if module.Key == key {
					repositories.ToggleBotFeature(chat.ID, key, module.DefaultEnabled, true)
					break
				}
			}
		}
		if !strings.Contains(key, ".") {
			rows = disableableModuleRows(registered, chat.ID)
			rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "SettingsMenu"}})
		} else {
			parts := strings.SplitN(key, ".", 2)
			for _, module := range registered {
				if module.Key == parts[0] {
					rows = disableableFeatureRows(module, parent, chat.ID)
					text = "<b>" + module.Name + "</b>\n\n" + l("settings.disable-enable-description")
					back := disableableBackCallback(module, parent)
					rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: back}})
					break
				}
			}
		}
	} else {
		parts := strings.SplitN(path, ".", 2)
		var selected *middlewares.ControlEntry
		for i := range registered {
			if registered[i].Key == parts[0] {
				selected = &registered[i]
				break
			}
		}
		if selected == nil {
			return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.disable-enable-not-found"), ShowAlert: true})
		}
		parent := ""
		if len(parts) == 2 {
			parent = parts[1]
		}
		rows = disableableFeatureRows(*selected, parent, chat.ID)
		text = "<b>" + selected.Name + "</b>\n\n" + l("settings.disable-enable-description")
		back := disableableBackCallback(*selected, parent)
		rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: back}})
	}
	if path == "" {
		rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "SettingsMenu"}})
	}
	_, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{ChatID: telegoutil.ID(chat.ID), MessageID: cb.Message.GetMessageID(), Text: text, ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: rows}, ParseMode: "HTML"})
	if err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return err
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

func disableableBackCallback(module middlewares.ControlEntry, parent string) string {
	if parent == "" {
		return "DisableAbleMenu$"
	}
	for _, feature := range module.Features {
		if feature.Key == parent {
			if feature.ParentKey == "" {
				return "DisableAbleMenu$" + module.Key
			}
			return "DisableAbleMenu$" + module.Key + "." + feature.ParentKey
		}
	}
	return "DisableAbleMenu$" + module.Key
}

func disableableModuleRows(registered []middlewares.ControlEntry, chatID int64) [][]telego.InlineKeyboardButton {
	var rows [][]telego.InlineKeyboardButton
	for _, module := range registered {
		enabled := repositories.GetBotFeatureEnabled(chatID, module.Key, module.DefaultEnabled)
		icon := "✅️"
		if !enabled {
			icon = "❌️"
		}
		rows = append(rows, []telego.InlineKeyboardButton{{Text: module.Name, CallbackData: "DisableAbleMenu$" + module.Key}, {Text: icon, CallbackData: "DisableAbleMenu$toggle." + module.Key}})
	}
	return rows
}

func disableableFeatureRows(module middlewares.ControlEntry, parent string, chatID int64) [][]telego.InlineKeyboardButton {
	var rows [][]telego.InlineKeyboardButton
	for _, feature := range module.Features {
		if feature.ParentKey != parent {
			continue
		}
		enabled := repositories.GetBotFeatureEnabled(chatID, module.Key+"."+feature.Key, feature.DefaultEnabled)
		icon := "✅️"
		if !enabled {
			icon = "❌️"
		}
		callback := "DisableAbleMenu$" + module.Key
		if feature.Kind == "submodule" {
			hasChildren := false
			for _, child := range module.Features {
				if child.ParentKey == feature.Key {
					hasChildren = true
					break
				}
			}
			if hasChildren {
				callback += "." + feature.Key
			} else {
				callback = "DisableAbleMenu$toggle." + module.Key + "." + feature.Key
			}
		}
		rows = append(rows, []telego.InlineKeyboardButton{{Text: feature.Name, CallbackData: callback}, {Text: icon, CallbackData: "DisableAbleMenu$toggle." + module.Key + "." + feature.Key}})
	}
	return rows
}

func renderMediaConfig(ctx *telegohandler.Context, update telego.Update, handleAction bool) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if chat.Type != telego.ChatTypePrivate && !admin.CheckAdmin(ctx, update, ctx.Bot(), admin.PermChangeInfo, l) {
		return nil
	}
	chatID := chat.ID
	if handleAction {
		parts := strings.Split(cb.Data, "|")
		action := ""
		if len(parts) > 1 {
			action = parts[1]
		}
		if action == "noop" {
			return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
		}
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
	}
	chatSettings := repositories.GetChatSettings(chatID)
	active := chatSettings.AutoMediaEnabled == nil || *chatSettings.AutoMediaEnabled
	rows := make([][]telego.InlineKeyboardButton, 0, len(middlewares.Media.GetRegistered())+2)
	statusFor := map[bool]string{true: "✅️", false: "❌️"}
	rows = append(rows, []telego.InlineKeyboardButton{
		{Text: l("buttons.auto-media"), CallbackData: "MediaConfig|noop"},
		{Text: statusFor[active], CallbackData: "MediaConfig|toggle"},
	})

	for _, media := range middlewares.Media.GetRegistered() {
		enabled, configured := chatSettings.AutoMedia[media.Key]
		if !configured {
			enabled = media.DefaultEnabled
		}
		callback := "MediaConfig|media|" + media.Key
		if !active {
			callback = "MediaConfig|noop"
		}
		rows = append(rows, []telego.InlineKeyboardButton{
			{Text: media.Name, CallbackData: "MediaConfig|noop"},
			{Text: statusFor[enabled && active], CallbackData: callback},
		})
	}
	rows = append(rows, []telego.InlineKeyboardButton{{Text: l("buttons.back"), CallbackData: "SettingsMenu"}})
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

func renderStreamingStyles(ctx *telegohandler.Context, update telego.Update) error {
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
	markup := streamingStylesMenu(l, settings.Style)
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

func renderStreamingRedirects(ctx *telegohandler.Context, update telego.Update) error {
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
	markup := streamingRedirectsMenu(l, miscSettings.RedirectLastFMToListenBrainz, miscSettings.RedirectLastFMToStatsFM)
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

func WeatherConfigMenu(ctx *telegohandler.Context, update telego.Update) error {
	return renderWeatherConfig(ctx, update, false)
}

func WeatherConfigButtonCallback(ctx *telegohandler.Context, update telego.Update) error {
	return renderWeatherConfig(ctx, update, true)
}

func renderWeatherConfig(ctx *telegohandler.Context, update telego.Update, handleAction bool) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if chat.Type != telego.ChatTypePrivate {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: l("settings.user-private-only"), ShowAlert: true})
	}
	weatherSettings := repositories.GetWeatherSettings(cb.From.ID)
	showStyles := false
	if handleAction {
		parts := strings.Split(cb.Data, "|")
		if len(parts) > 1 {
			switch parts[1] {
			case "civil-defense":
				weatherSettings = repositories.ToggleWeatherCivilDefense(cb.From.ID)
			case "save-location":
				weatherSettings = repositories.ToggleWeatherSaveLastLocation(cb.From.ID)
			case "styles":
				showStyles = true
				if len(parts) > 2 && parts[2] != "" {
					weatherSettings = repositories.SetWeatherCardStyle(cb.From.ID, parts[2])
				}
			}
		}
	}
	text := "<b>" + l("settings.weather") + "</b>\n\n" + l("settings.weather-description")
	markup := weatherMenu(l, weatherSettings, i18n.Language(chat) == "pt_br")
	if showStyles {
		text = "<b>" + l("settings.weather-card-style") + "</b>\n\n" + l("settings.weather-style-description")
		markup = weatherStylesMenu(l, weatherSettings.Style)
	}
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
