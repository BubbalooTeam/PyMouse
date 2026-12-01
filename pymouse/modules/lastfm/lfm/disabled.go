package lfm

import (
	"pymouse/pymouse/helpers/i18n"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

// Disabled replaces every lastfm command (/lfm, /lt, /lastfm, /set, /unset)
// once LASTFM_API_KEY is unset: rather than going silent, it tells the user
// the module is gone and where to go instead. Registered by loaders.go only
// in the disabled branch.
func Disabled(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	l := i18n.Locale(update.Message.Chat)

	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:    telegoutil.ID(update.Message.Chat.ID),
		Text:      l("lastfm.disabled"),
		ParseMode: "HTML",
		ReplyParameters: &telego.ReplyParameters{
			MessageID: update.Message.MessageID,
		},
	})
	return nil
}

// DisabledInline is the inline-mode (@PyMouseBOT lfm) equivalent of Disabled.
func DisabledInline(ctx *telegohandler.Context, query telego.InlineQuery) error {
	bot := ctx.Bot()
	l := i18n.Locale(telego.Chat{
		ID:   query.From.ID,
		Type: telego.ChatTypePrivate,
	})

	text := l("lastfm.disabled")
	return bot.AnswerInlineQuery(ctx, &telego.AnswerInlineQueryParams{
		InlineQueryID: query.ID,
		CacheTime:     3600, // this isn't changing again any time soon
		IsPersonal:    true,
		Results: []telego.InlineQueryResult{
			&telego.InlineQueryResultArticle{
				Type:        "article",
				ID:          "lfm-disabled",
				Title:       "Last.fm",
				Description: stripHTML(text),
				InputMessageContent: &telego.InputTextMessageContent{
					MessageText: text,
					ParseMode:   "HTML",
				},
			},
		},
	})
}
