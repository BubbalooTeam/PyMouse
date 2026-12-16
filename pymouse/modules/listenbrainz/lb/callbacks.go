package lb

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/experiments"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/helpers/scrobblecard"
	"strconv"
	"strings"

	"github.com/cavaliergopher/grab/v3"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

// recentLimit is how many listens the "+" button expands to.
const recentLimit = 5

// fontSet is the same Fonts literal used by NowPlaying; kept here so the
// callback handlers can regenerate cards without duplicating the paths.
func fontSet() scrobblecard.Fonts {
	return scrobblecard.Fonts{
		OpenSans: "pymouse/assets/fonts/opensans.ttf",
		Rounded:  "pymouse/assets/fonts/SF-Pro-Rounded-Semibold.otf",
		Arial:    "pymouse/assets/fonts/arial.ttf",
		Unicode:  "pymouse/assets/fonts/notosans-unicode.ttf",
		CJK:      "pymouse/assets/fonts/notosanscjk-sc.otf",
		Emoji:    "pymouse/assets/fonts/emoji/AppleColorEmoji-Linux.ttf",
	}
}

// parseOwner extracts the owner userID from a "prefix|userID" callback data
// and reports whether the caller is that owner.
func parseOwner(data string, fromID int64) (int64, bool) {
	parts := strings.Split(data, "|")
	if len(parts) != 2 {
		return 0, false
	}
	uid, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return uid, uid == fromID
}

// denyOthers answers the callback with an alert when someone other than the
// card's owner taps the button.
func denyOthers(bot *telego.Bot, ctx context.Context, queryID, msg string) error {
	return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: queryID,
		Text:            msg,
		ShowAlert:       true,
	})
}

// ExpandRecent handles the "+" button: replaces the now-playing photo with a
// list of the owner's last `recentLimit` listens.
func ExpandRecent(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	callback := update.CallbackQuery
	l := i18n.Locale(callback.Message.GetChat())

	ownerID, ok := parseOwner(callback.Data, callback.From.ID)
	if !ok {
		return denyOthers(bot, ctx, callback.ID, l("listenbrainz.recent.not-yours"))
	}

	username := repositories.GetListenBrainzUsername(ownerID)
	httpClient := rapidhttp.GetHTTPClient()

	tracks, err := getRecentEntries(httpClient, ownerID, username, recentLimit)
	if err != nil {
		return denyOthers(bot, ctx, callback.ID, l("listenbrainz.nowplaying.error"))
	}

	entries := make([]scrobblecard.RecentEntry, 0, len(tracks))
	for _, t := range tracks {
		entries = append(entries, scrobblecard.RecentEntry{
			Track:  t.Track,
			Artist: t.Artist,
			Image:  t.Image,
			Now:    t.Now,
		})
	}

	imgPath, err := scrobblecard.DrawRecentScrobble(
		scrobblecard.ScrobbleDir("listenbrainz"),
		scrobblecard.RecentOptions{
			Username: username,
			Entries:  entries,
			Fonts:    fontSet(),
			Header:   l("listenbrainz.recent.header"),
			Avatar:   scrobblecard.FetchTelegramAvatar(ctx, bot, ownerID),
			Grab:     grab.NewClient(),
		},
	)
	if err != nil {
		return denyOthers(bot, ctx, callback.ID, l("listenbrainz.nowplaying.error"))
	}
	imF, err := os.Open(imgPath)
	if err != nil {
		return denyOthers(bot, ctx, callback.ID, l("listenbrainz.nowplaying.error"))
	}
	defer func() {
		imF.Close()
		os.Remove(imgPath)
	}()

	profileBtn := []telego.InlineKeyboardButton{
		{Text: "👤 " + l("listenbrainz.recent.profile-btn"), URL: "https://listenbrainz.org/user/" + url.PathEscape(username)},
		{Text: "↩️ " + l("listenbrainz.recent.back-btn"), CallbackData: fmt.Sprintf("lb_back|%d", ownerID)},
	}

	if _, err := bot.EditMessageMedia(ctx, &telego.EditMessageMediaParams{
		ChatID:    telegoutil.ID(callback.Message.GetChat().ID),
		MessageID: callback.Message.GetMessageID(),
		Media: &telego.InputMediaPhoto{
			Type:  "photo",
			Media: telego.InputFile{File: imF},
		},
		ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{profileBtn}},
	}); err != nil {
		// editing can fail if the message is unchanged; not fatal
	}

	return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: callback.ID,
	})
}

// BackToNowPlaying handles the "← back" button: regenerates the original
// now-playing card and swaps it back in.
func BackToNowPlaying(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	callback := update.CallbackQuery
	l := i18n.Locale(callback.Message.GetChat())

	ownerID, ok := parseOwner(callback.Data, callback.From.ID)
	if !ok {
		return denyOthers(bot, ctx, callback.ID, l("listenbrainz.recent.not-yours"))
	}

	username := repositories.GetListenBrainzUsername(ownerID)
	httpClient := rapidhttp.GetHTTPClient()
	glabClient := grab.NewClient()

	trackInfo, err := getTrack(httpClient, ownerID, username)
	if err != nil {
		return denyOthers(bot, ctx, callback.ID, l("listenbrainz.nowplaying.error"))
	}

	imageURL := trackInfo.Image
	if imageURL == "" {
		imageURL = "https://telegra.ph/file/bdcf492162713ea5633a1.jpg"
	}
	listeningText := getListeningText(trackInfo, l)

	settings := repositories.GetNowListeningSettings(ownerID)

	imgPath, err := scrobblecard.DrawScrobbleWithOptions(
		glabClient, scrobblecard.ScrobbleDir("listenbrainz"), imageURL, trackInfo.Track, trackInfo.Artist,
		username, listeningText, false, "", "", fontSet(),
		scrobblecard.CardOptions{
			Style:             scrobblecard.CardStyle(settings.Style),
			Avatar:            scrobblecard.FetchAvatarForStyle(ctx, bot, ownerID, settings.Style),
			ShowCoverProvider: experiments.Enabled(ownerID, experiments.CoverProviderVisible),
			Platform:          "ListenBrainz",
			SoundMatched:      &trackInfo.SoundMatched,
			ProviderStatus:    trackInfo.CoverStatus,
		},
	)
	if err != nil {
		return denyOthers(bot, ctx, callback.ID, l("listenbrainz.nowplaying.error"))
	}
	imF, err := os.Open(imgPath)
	if err != nil {
		return denyOthers(bot, ctx, callback.ID, l("listenbrainz.nowplaying.error"))
	}
	defer func() {
		imF.Close()
		os.Remove(imgPath)
	}()

	rows := [][]telego.InlineKeyboardButton{{
		{Text: "🎵 " + l("listenbrainz.recent.profile-btn"), URL: "https://listenbrainz.org/user/" + url.PathEscape(username)},
		{Text: "📋 " + l("listenbrainz.recent.expand-btn"), CallbackData: fmt.Sprintf("lb_recent|%d", ownerID)},
	}}

	if _, err := bot.EditMessageMedia(ctx, &telego.EditMessageMediaParams{
		ChatID:    telegoutil.ID(callback.Message.GetChat().ID),
		MessageID: callback.Message.GetMessageID(),
		Media: &telego.InputMediaPhoto{
			Type:    "photo",
			Media:   telego.InputFile{File: imF},
			Caption: scrobblecard.StatusEmoji(trackInfo.Now),
		},
		ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: rows},
	}); err != nil {
		// editing can fail if the message is unchanged; not fatal
	}

	return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: callback.ID,
	})
}
