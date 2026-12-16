package lastfm

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/config"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/helpers/utils"
	"pymouse/pymouse/middlewares"
	"pymouse/pymouse/modules/lastfm/lfm"
	"pymouse/pymouse/modules/lastfm/set"
	"pymouse/pymouse/modules/listenbrainz/lb"
	lbset "pymouse/pymouse/modules/listenbrainz/set"
	sfset "pymouse/pymouse/modules/statsfm/set"
	"pymouse/pymouse/modules/statsfm/sf"
	"regexp"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Help.RegisterHelp("LastFM")

	// /set and /unset are shared entry points:
	//   /set lb <username> / /unset lb -> ListenBrainz
	//   /set sf <username> / /unset sf -> stats.fm
	//   /set <username>    / /unset    -> Last.fm (when enabled)
	bS.Handler.Handle(setUser, telegram.Command("set", bS.Client.Username()))
	bS.Handler.Handle(unsetUser, telegram.Command("unset", bS.Client.Username()))

	// Deprecation note (2026-12-01): Last.fm is requiring a paid Pro plan for
	// API keys (https://support.last.fm/t/api-keys-will-require-pro-from-1st-december/121030).
	// To disable this module once the key stops working, just blank/remove
	// LASTFM_API_KEY in .env, nothing else to change. See listenbrainz/ for
	// the keyless replacement.
	if config.LastFMAPIKey != "" {
		bS.Handler.Handle(nowPlaying,
			telegohandler.Or(
				telegram.Command("lfm", bS.Client.Username()),
				telegram.Command("lt", bS.Client.Username()),
				telegram.Command("lastfm", bS.Client.Username()),
				telegohandler.TextMatches(regexp.MustCompile(`(?i)^\s*lt\s*$`)),
			))
		// "+" expands the now-playing card into the last 5 scrobbles; "back"
		// restores it. Both are owner-only (validated inside the handlers).
		bS.Handler.Handle(lfm.ExpandRecent, telegohandler.CallbackDataMatches(regexp.MustCompile(`^lfm_recent\|(\d+)$`)))
		bS.Handler.Handle(lfm.BackToNowPlaying, telegohandler.CallbackDataMatches(regexp.MustCompile(`^lfm_back\|(\d+)$`)))
		// Inline mode: @PyMouseBOT lfm (also "lt", "lastfm") shows the caller's
		// now-playing. Requires inline mode enabled in BotFather (/setinline).
		bS.Handler.HandleInlineQuery(nowPlayingInline,
			telegohandler.InlineQueryMatches(regexp.MustCompile(`(?i)\b(lfm|lt|lastfm)\b`)))
		return
	}

	// Disabled: still route through nowPlaying/nowPlayingInline so users who
	// enabled RedirectLastFMToListenBrainz or RedirectLastFMToStatsFM in
	// /settings get redirected instead of seeing the deprecation notice.
	bS.Handler.Handle(nowPlaying,
		telegohandler.Or(
			telegram.Command("lfm", bS.Client.Username()),
			telegram.Command("lt", bS.Client.Username()),
			telegram.Command("lastfm", bS.Client.Username()),
			telegohandler.TextMatches(regexp.MustCompile(`(?i)^\s*lt\s*$`)),
		))
	bS.Handler.HandleInlineQuery(nowPlayingInline,
		telegohandler.InlineQueryMatches(regexp.MustCompile(`(?i)\b(lfm|lt|lastfm)\b`)))
}

func setUser(ctx *telegohandler.Context, update telego.Update) error {
	args := strings.Fields(utils.GetArgs(update))
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "lb", "listenbrainz":
			return lbset.SetUserWithQuery(ctx, update, strings.Join(args[1:], " "))
		case "sf", "statsfm":
			return sfset.SetUserWithQuery(ctx, update, strings.Join(args[1:], " "))
		case "lfm", "lastfm":
			// Explicit escape hatch: forces the Last.fm path even when the
			// Last.fm username itself happens to be "lb"/"sf"/"listenbrainz"/
			// "statsfm" (which the branches above would otherwise swallow).
			if config.LastFMAPIKey != "" {
				return set.SetUserWithQuery(ctx, update, strings.Join(args[1:], " "))
			}
			return lfm.Disabled(ctx, update)
		}
	}
	if config.LastFMAPIKey != "" {
		return set.SetUser(ctx, update)
	}
	return lfm.Disabled(ctx, update)
}

func unsetUser(ctx *telegohandler.Context, update telego.Update) error {
	args := strings.Fields(utils.GetArgs(update))
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "lb", "listenbrainz":
			return lbset.UnsetUser(ctx, update)
		case "sf", "statsfm":
			return sfset.UnsetUser(ctx, update)
		}
	}
	if config.LastFMAPIKey != "" {
		return set.UnsetUser(ctx, update)
	}
	return lfm.Disabled(ctx, update)
}

// nowPlaying applies the user preference without registering a second
// handler, which also prevents redirect loops.
func nowPlaying(ctx *telegohandler.Context, update telego.Update) error {
	if update.Message != nil && update.Message.From != nil {
		misc := repositories.GetMiscSettings(update.Message.From.ID)
		if misc.RedirectLastFMToListenBrainz {
			return lb.NowPlaying(ctx, update)
		}
		if misc.RedirectLastFMToStatsFM {
			return sf.NowPlaying(ctx, update)
		}
	}
	if config.LastFMAPIKey != "" {
		return lfm.NowPlaying(ctx, update)
	}
	return lfm.Disabled(ctx, update)
}

func nowPlayingInline(ctx *telegohandler.Context, query telego.InlineQuery) error {
	misc := repositories.GetMiscSettings(query.From.ID)
	if misc.RedirectLastFMToListenBrainz {
		return lb.NowPlayingInline(ctx, query)
	}
	if misc.RedirectLastFMToStatsFM {
		return sf.NowPlayingInline(ctx, query)
	}
	if config.LastFMAPIKey != "" {
		return lfm.NowPlayingInline(ctx, query)
	}
	return lfm.DisabledInline(ctx, query)
}
