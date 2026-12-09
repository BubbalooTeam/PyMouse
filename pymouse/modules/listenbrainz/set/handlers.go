package set

import (
	"fmt"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/exception"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/helpers/utils"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

func SetUser(ctx *telegohandler.Context, update telego.Update) (err error) {
	return SetUserWithQuery(ctx, update, utils.GetArgs(update))
}

func SetUserWithQuery(ctx *telegohandler.Context, update telego.Update, rawQuery string) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = exception.Report(ctx, update, fmt.Errorf("%v", recovered))
		}
	}()
	bot := ctx.Bot()
	l := i18n.Locale(update.Message.Chat)

	query := strings.ToLower(strings.TrimSpace(rawQuery))
	if query == "" {
		bot.SendMessage(
			ctx,
			&telego.SendMessageParams{
				ChatID:    telegoutil.ID(update.Message.Chat.ID),
				Text:      l("listenbrainz.set.no-username-provided"),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: update.Message.MessageID,
				},
				ReplyMarkup: &telego.InlineKeyboardMarkup{
					InlineKeyboard: [][]telego.InlineKeyboardButton{
						{
							telego.InlineKeyboardButton{
								Text: l("buttons.create-listenbrainz"),
								URL:  "https://listenbrainz.org/login/",
							},
						},
					},
				},
			},
		)
		return nil
	}

	httpClient := rapidhttp.GetHTTPClient()
	username := normalizeUsername(query)
	if !CheckUsername(httpClient, username) {
		bot.SendMessage(
			ctx,
			&telego.SendMessageParams{
				ChatID:    telegoutil.ID(update.Message.Chat.ID),
				Text:      l("listenbrainz.invalid-username"),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: update.Message.MessageID,
				},
			},
		)
		return nil
	}

	repositories.SetListenBrainzUsername(update.Message.From.ID, username)
	bot.SendMessage(
		ctx,
		&telego.SendMessageParams{
			ChatID:    telegoutil.ID(update.Message.Chat.ID),
			Text:      fmt.Sprintf(l("listenbrainz.set.username-set"), username),
			ParseMode: "HTML",
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
		},
	)
	return nil
}

func UnsetUser(ctx *telegohandler.Context, update telego.Update) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = exception.Report(ctx, update, fmt.Errorf("%v", recovered))
		}
	}()
	bot := ctx.Bot()
	l := i18n.Locale(update.Message.Chat)

	username := repositories.GetListenBrainzUsername(update.Message.From.ID)
	if username == "" {
		bot.SendMessage(
			ctx,
			&telego.SendMessageParams{
				ChatID:    telegoutil.ID(update.Message.Chat.ID),
				Text:      l("listenbrainz.set.no-username-set"),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: update.Message.MessageID,
				},
			},
		)
		return nil
	}

	repositories.UnSetListenBrainzUsername(update.Message.From.ID)
	bot.SendMessage(
		ctx,
		&telego.SendMessageParams{
			ChatID:    telegoutil.ID(update.Message.Chat.ID),
			Text:      l("listenbrainz.set.username-unset"),
			ParseMode: "HTML",
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
		},
	)
	return nil
}
