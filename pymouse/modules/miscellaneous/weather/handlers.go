package weather

import (
	"fmt"
	"os"
	"pymouse/pymouse/database/models"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/utils"
	"strings"
	"sync"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

var (
	botNameOnce sync.Once
	botName     string
)

// botDisplayName is the bot's display name, shown on the extended card.
func botDisplayName(ctx *telegohandler.Context) string {
	botNameOnce.Do(func() {
		if me, err := ctx.Bot().GetMe(ctx); err == nil && me != nil {
			botName = me.FirstName
		}
	})
	if botName == "" {
		return ctx.Bot().Username()
	}
	return botName
}

// weatherKeyboard builds the card buttons. The first one toggles between the
// normal and the extended card ("Extender" / "Voltar"); "Salvar Local" is only
// added when the user has the save-location option enabled and the card is not
// already for their saved location (see showSaveLocationButton).
func weatherKeyboard(l func(string) string, token string, extended, saveLocation bool) *telego.InlineKeyboardMarkup {
	label := l("weather.extend")
	if extended {
		label = l("weather.back")
	}
	row := []telego.InlineKeyboardButton{
		{Text: label, CallbackData: "weather|extend|" + token},
	}
	if saveLocation {
		row = append(row, telego.InlineKeyboardButton{
			Text: l("weather.save-location"), CallbackData: "weather|save|" + token,
		})
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{row}}
}

// sameLocation reports whether two location queries name the same place,
// ignoring case and surrounding/repeated whitespace.
func sameLocation(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// showSaveLocationButton reports whether the "Salvar Local" button makes
// sense: the option is enabled and the location is not already the user's
// saved one.
func showSaveLocationButton(settings models.WeatherSettings, query string) bool {
	return settings.SaveLastLocation && !sameLocation(settings.LastLocation, query)
}

func WeatherHandler(ctx *telegohandler.Context, update telego.Update) error {
	if update.Message == nil {
		return nil
	}
	bot := ctx.Bot()
	l := i18n.Locale(update.Message.Chat)

	userID := int64(0)
	if update.Message.From != nil {
		userID = update.Message.From.ID
	}
	settings := repositories.GetWeatherSettings(userID)

	weatherQuery := utils.GetArgs(update)
	if weatherQuery == "" {
		if settings.SaveLastLocation && settings.LastLocation != "" {
			weatherQuery = settings.LastLocation
		}
	}
	if weatherQuery == "" {
		bot.SendMessage(
			ctx,
			&telego.SendMessageParams{
				ChatID:    telegoutil.ID(update.Message.Chat.ID),
				Text:      l("weather.checkers.location-not-provided"),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: update.Message.MessageID,
				},
			},
		)
		return nil
	}

	options := WeatherOptions{
		Style:        NormalizeWeatherStyle(settings.Style),
		CivilDefense: settings.CivilDefense,
		BotName:      botDisplayName(ctx),
		SaveLocation: showSaveLocationButton(settings, weatherQuery),
	}

	response, err := GetWeatherResponse(weatherQuery, l, options)
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "failed to extract location informations: location not found"):
			bot.SendMessage(
				ctx,
				&telego.SendMessageParams{
					ChatID:    telegoutil.ID(update.Message.Chat.ID),
					Text:      l("weather.checkers.location-not-found"),
					ParseMode: "HTML",
					ReplyParameters: &telego.ReplyParameters{
						MessageID: update.Message.MessageID,
					},
				},
			)
			return nil
		default:
			logrus.Error(err)
			return nil
		}
	}

	filename, err := MakeWeatherInterface(response, l, options)
	if err != nil {
		logrus.Error(err)
		return nil
	}

	// The first searched location becomes the saved one; after that it only
	// changes through the "Salvar Local" button.
	if settings.SaveLastLocation && settings.LastLocation == "" && userID != 0 {
		repositories.SetWeatherLastLocation(userID, weatherQuery)
		options.SaveLocation = false
	}

	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer func() {
		file.Close()
		os.Remove(filename)
	}()

	token := CacheWeather(response, options)
	bot.SendPhoto(
		ctx,
		&telego.SendPhotoParams{
			ChatID: telegoutil.ID(update.Message.Chat.ID),
			Photo:  telegoutil.File(file),
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
			ReplyMarkup: weatherKeyboard(l, token, false, options.SaveLocation),
		},
	)
	return nil
}

// WeatherExtendCallback handles the Extender/Voltar button: it flips the cached
// card between the normal and the extended layout and EDITS the existing
// message (image and button) instead of sending a new one.
func WeatherExtendCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	parts := strings.Split(cb.Data, "|")
	if len(parts) < 3 {
		return nil
	}
	token := parts[2]

	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)

	_, options, ok := GetCachedWeather(token)
	if !ok {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("weather.extend-expired"),
			ShowAlert:       true,
		})
	}

	filename, extended, err := ToggleWeatherToken(token, l)
	if err != nil {
		logrus.Error(err)
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
	}

	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer func() {
		file.Close()
		os.Remove(filename)
	}()

	if err := ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID}); err != nil {
		return err
	}

	_, err = ctx.Bot().EditMessageMedia(ctx, &telego.EditMessageMediaParams{
		ChatID:    telegoutil.ID(chat.ID),
		MessageID: cb.Message.GetMessageID(),
		Media: &telego.InputMediaPhoto{
			Type:  "photo",
			Media: telego.InputFile{File: file},
		},
		ReplyMarkup: weatherKeyboard(l, token, extended, options.SaveLocation),
	})
	return err
}

// WeatherSaveLocationCallback handles the "Salvar Local" button: it stores the
// location shown on the card as the user's saved location.
func WeatherSaveLocationCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	if cb == nil || cb.Message == nil {
		return nil
	}
	parts := strings.Split(cb.Data, "|")
	if len(parts) < 3 {
		return nil
	}

	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)

	token := parts[2]
	response, options, ok := GetCachedWeather(token)
	if !ok || strings.TrimSpace(response.Query) == "" {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("weather.extend-expired"),
			ShowAlert:       true,
		})
	}

	settings := repositories.GetWeatherSettings(cb.From.ID)
	if !settings.SaveLastLocation {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
	}
	repositories.SetWeatherLastLocation(cb.From.ID, response.Query)

	place := response.Query
	if response.LocationInfo != nil {
		place = strings.TrimSpace(strings.Split(response.LocationInfo.LocationName, ",")[0])
	}
	if err := ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            fmt.Sprintf(l("weather.location-saved"), place),
	}); err != nil {
		return err
	}

	// The location is now the saved one: drop the button from the card.
	options.SaveLocation = false
	updateCachedWeatherOptions(token, options)
	_, err := ctx.Bot().EditMessageReplyMarkup(ctx, &telego.EditMessageReplyMarkupParams{
		ChatID:      telegoutil.ID(chat.ID),
		MessageID:   cb.Message.GetMessageID(),
		ReplyMarkup: weatherKeyboard(l, token, options.Extended, false),
	})
	if err != nil && strings.Contains(err.Error(), "message is not modified") {
		return nil
	}
	return err
}
