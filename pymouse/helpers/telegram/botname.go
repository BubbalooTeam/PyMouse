package telegram

import (
	"sync"

	"github.com/mymmrac/telego/telegohandler"
)

var (
	botNameOnce sync.Once
	botName     string
)

// BotDisplayName returns the bot's display name (its first name on Telegram),
// fetched once with getMe. It falls back to the username when unavailable.
func BotDisplayName(ctx *telegohandler.Context) string {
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
