package weather

import (
	"os"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/utils"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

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

	response, err := GetWeatherResponse(weatherQuery, l)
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

	options := WeatherOptions{
		Style:        NormalizeWeatherStyle(settings.Style),
		CivilDefense: settings.CivilDefense,
	}
	filename, err := MakeWeatherInterface(response, l, options)
	if err != nil {
		logrus.Error(err)
		return nil
	}

	if settings.SaveLastLocation && userID != 0 {
		repositories.SetWeatherLastLocation(userID, weatherQuery)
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
			ReplyMarkup: &telego.InlineKeyboardMarkup{
				InlineKeyboard: [][]telego.InlineKeyboardButton{
					{{Text: l("weather.extend"), CallbackData: "weather|extend|" + token}},
				},
			},
		},
	)
	return nil
}

// WeatherExtendCallback re-renders a cached weather card with the extended
// forecast. The Civil Defense API is not connected yet; its option is already
// stored and will gate the extra section once that integration exists.
func WeatherExtendCallback(ctx *telegohandler.Context, update telego.Update) error {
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

	response, options, ok := GetCachedWeather(parts[2])
	if !ok {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("weather.extend-expired"),
			ShowAlert:       true,
		})
	}

	options.Extended = true
	filename, err := MakeWeatherInterface(response, l, options)
	if err != nil {
		logrus.Error(err)
		return nil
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
		ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{{{Text: l("weather.extend"), CallbackData: "weather|extend|" + parts[2]}}}},
	})
	return err
}
