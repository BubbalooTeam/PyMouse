package set

import (
	"fmt"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/helpers/utils"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

func SetUser(ctx *telegohandler.Context, update telego.Update) error {
	return SetUserWithQuery(ctx, update, utils.GetArgs(update))
}

// SetUserWithQuery is SetUser with the username query supplied explicitly,
// for callers that already stripped a leading service keyword (e.g. /set
// lastfm/lfm <username>, see lastfm/loaders.go's setUser dispatcher).
func SetUserWithQuery(ctx *telegohandler.Context, update telego.Update, rawQuery string) error {
	bot := ctx.Bot()
	l := i18n.Locale(update.Message.Chat)

	query := strings.ToLower(rawQuery)
	if query == "" {
		bot.SendMessage(
			ctx,
			&telego.SendMessageParams{
				ChatID:    telegoutil.ID(update.Message.Chat.ID),
				Text:      l("lastfm.set.no-username-provided"),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: update.Message.MessageID,
				},
				ReplyMarkup: &telego.InlineKeyboardMarkup{
					InlineKeyboard: [][]telego.InlineKeyboardButton{
						{
							telego.InlineKeyboardButton{
								Text: l("buttons.create-lastfm"),
								URL:  "https://www.last.fm/join",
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
				Text:      l("lastfm.invalid-username"),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: update.Message.MessageID,
				},
			},
		)
		return nil
	}

	repositories.SetLastFMUsername(update.Message.From.ID, username)
	bot.SendMessage(
		ctx,
		&telego.SendMessageParams{
			ChatID:    telegoutil.ID(update.Message.Chat.ID),
			Text:      fmt.Sprintf(l("lastfm.set.username-set"), username),
			ParseMode: "HTML",
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
		},
	)
	return nil
}

func UnsetUser(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	l := i18n.Locale(update.Message.Chat)

	username := repositories.GetLastFMUsername(update.Message.From.ID)
	if username == "" {
		bot.SendMessage(
			ctx,
			&telego.SendMessageParams{
				ChatID:    telegoutil.ID(update.Message.Chat.ID),
				Text:      l("lastfm.set.no-username-set"),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: update.Message.MessageID,
				},
			},
		)
		return nil
	}

	repositories.UnSetLastFMUsername(update.Message.From.ID)
	bot.SendMessage(
		ctx,
		&telego.SendMessageParams{
			ChatID:    telegoutil.ID(update.Message.Chat.ID),
			Text:      l("lastfm.set.username-unset"),
			ParseMode: "HTML",
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
		},
	)
	return nil
}
