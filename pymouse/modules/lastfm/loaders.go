package lastfm

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/config"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"
	"pymouse/pymouse/modules/lastfm/lfm"
	"pymouse/pymouse/modules/lastfm/set"
	"regexp"

	"github.com/mymmrac/telego/telegohandler"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Help.RegisterHelp("LastFM")

	// Deprecation note (2026-12-01): Last.fm is requiring a paid Pro plan for
	// API keys (https://support.last.fm/t/api-keys-will-require-pro-from-1st-december/121030).
	// To disable this module once the key stops working, just blank/remove
	// LASTFM_API_KEY in .env, nothing else to change. See listenbrainz/ for
	// the keyless replacement.
	if config.LastFMAPIKey != "" {
		bS.Handler.Handle(lfm.NowPlaying,
			telegohandler.Or(
				telegram.Command("lfm", bS.Client.Username()),
				telegram.Command("lt", bS.Client.Username()),
				telegram.Command("lastfm", bS.Client.Username()),
				telegohandler.TextMatches(regexp.MustCompile(`^(?:lt)`)),
			))
		bS.Handler.Handle(set.SetUser, telegram.Command("set", bS.Client.Username()))
		bS.Handler.Handle(set.UnsetUser, telegram.Command("unset", bS.Client.Username()))
		// "+" expands the now-playing card into the last 5 scrobbles; "back"
		// restores it. Both are owner-only (validated inside the handlers).
		bS.Handler.Handle(lfm.ExpandRecent, telegohandler.CallbackDataMatches(regexp.MustCompile(`^lfm_recent\|(\d+)$`)))
		bS.Handler.Handle(lfm.BackToNowPlaying, telegohandler.CallbackDataMatches(regexp.MustCompile(`^lfm_back\|(\d+)$`)))
		// Inline mode: @PyMouseBOT lfm (also "lt", "lastfm") shows the caller's
		// now-playing. Requires inline mode enabled in BotFather (/setinline).
		bS.Handler.HandleInlineQuery(lfm.NowPlayingInline,
			telegohandler.InlineQueryMatches(regexp.MustCompile(`(?i)\b(lfm|lt|lastfm)\b`)))
		return
	}

	// Disabled: reply with a deprecation notice instead of going silent, so
	// users who still type /lfm, /set, etc. know why nothing happens and
	// where to go instead (/lb for ListenBrainz, /sf for stats.fm).
	bS.Handler.Handle(lfm.Disabled,
		telegohandler.Or(
			telegram.Command("lfm", bS.Client.Username()),
			telegram.Command("lt", bS.Client.Username()),
			telegram.Command("lastfm", bS.Client.Username()),
			telegram.Command("set", bS.Client.Username()),
			telegram.Command("unset", bS.Client.Username()),
			telegohandler.TextMatches(regexp.MustCompile(`^(?:lt)`)),
		))
	bS.Handler.HandleInlineQuery(lfm.DisabledInline,
		telegohandler.InlineQueryMatches(regexp.MustCompile(`(?i)\b(lfm|lt|lastfm)\b`)))
}
