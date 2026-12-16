package lfm

import (
	"fmt"
	"net/url"
	"os"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/experiments"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/helpers/scrobblecard"

	"github.com/cavaliergopher/grab/v3"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

func NowPlaying(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	chat := update.Message.Chat
	l := i18n.Locale(chat)
	language := i18n.Language(chat)

	glabClient := grab.NewClient()

	username := repositories.GetLastFMUsername(update.Message.From.ID)
	if username == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:    telegoutil.ID(update.Message.Chat.ID),
			Text:      l("lastfm.nowplaying.no-username-set"),
			ParseMode: "HTML",
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
		})
		return nil
	}

	httpClient := rapidhttp.GetHTTPClient()

	trackInfo, err := getTrack(httpClient, username)
	if err != nil {
		var text string

		switch err.Error() {
		case "invalid username.":
			text = l("lastfm.invalid-username")

		case "no scrobbles found.":
			text = l("lastfm.nowplaying.no-scrobbles")

		default:
			text = l("lastfm.nowplaying.error")
		}

		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:    telegoutil.ID(update.Message.Chat.ID),
			Text:      text,
			ParseMode: "HTML",
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
		})

		return nil
	}

	listeningText := getListeningText(trackInfo, l, language)
	imageURL := trackInfo.Image
	if imageURL == "" {
		imageURL = "https://telegra.ph/file/bdcf492162713ea5633a1.jpg"
	}

	settings := repositories.GetNowListeningSettings(update.Message.From.ID)

	im, _ := scrobblecard.DrawScrobbleWithOptions(
		glabClient,
		scrobblecard.ScrobbleDir("lastfm"),
		imageURL,
		trackInfo.Track,
		trackInfo.Artist,
		username,
		listeningText,
		trackInfo.Loved,
		"icons/lastfm/loved.png",
		l("lastfm.nowplaying.loved"),
		fontSet(),
		scrobblecard.CardOptions{
			Style:             scrobblecard.CardStyle(settings.Style),
			Avatar:            scrobblecard.FetchAvatarForStyle(ctx, bot, update.Message.From.ID, settings.Style),
			ShowCoverProvider: experiments.Enabled(update.Message.From.ID, experiments.CoverProviderVisible),
			Platform:          "Last.fm",
		},
	)

	imF, _ := os.Open(im)
	defer func() {
		imF.Close()
		os.Remove(im)
	}()

	bot.SendPhoto(
		ctx,
		&telego.SendPhotoParams{
			ChatID: telegoutil.ID(update.Message.Chat.ID),
			Photo: telego.InputFile{
				File: imF,
			},
			Caption: scrobblecard.StatusEmoji(trackInfo.Now),
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
			ReplyMarkup: &telego.InlineKeyboardMarkup{
				InlineKeyboard: [][]telego.InlineKeyboardButton{
					{
						{
							Text: "🎵 Last.fm",
							URL:  trackInfo.LastFMURL,
						},
						{
							Text: "👤 " + l("lastfm.recent.profile-btn"),
							URL:  "https://www.last.fm/user/" + url.PathEscape(username),
						},
						{
							Text:         "📋 " + l("lastfm.recent.expand-btn"),
							CallbackData: fmt.Sprintf("lfm_recent|%d", update.Message.From.ID),
						},
					},
				},
			},
		},
	)

	return nil
}
