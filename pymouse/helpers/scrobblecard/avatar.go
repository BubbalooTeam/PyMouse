package scrobblecard

import (
	"context"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	"github.com/mymmrac/telego"
	"github.com/sirupsen/logrus"
)

// cloudAPIURL is Telegram's official Bot API server.
const cloudAPIURL = "https://api.telegram.org"

var (
	cloudBotOnce sync.Once
	cloudBot     *telego.Bot
)

// FetchAvatarForStyle only fetches the user's Telegram avatar for styles that
// display it: StyleNew and StyleNew2 share the same avatar slot, only the
// album-cover rendering differs between them.
func FetchAvatarForStyle(ctx context.Context, bot *telego.Bot, userID int64, style string) image.Image {
	switch NormalizeStyle(style) {
	case StyleNew, StyleNew2:
		return FetchTelegramAvatar(ctx, bot, userID)
	default:
		return nil
	}
}

// FetchTelegramAvatar fetches the user's primary Telegram profile photo as an
// image.Image, returning nil if the user has no photo or the download fails.
//
// Avatars always go through the official Bot API when possible: a local Bot
// API server (--local) answers getFile with a path on its own disk and does
// not serve file downloads, so the photo could not be fetched from it.
func FetchTelegramAvatar(ctx context.Context, bot *telego.Bot, userID int64) image.Image {
	if bot == nil || userID == 0 {
		return nil
	}

	if cloud := cloudBotFor(bot); cloud != bot {
		img, err := fetchAvatar(ctx, cloud, userID)
		if err == nil {
			return img
		}
		if err == errNoAvatar {
			return nil
		}
		logrus.WithError(err).Debug("Failed to fetch avatar from the official Bot API, trying the configured one")
	}

	img, err := fetchAvatar(ctx, bot, userID)
	if err != nil {
		logrus.WithError(err).Debug("Failed to fetch Telegram avatar")
		return nil
	}
	return img
}

// cloudBotFor returns a client for the official Bot API with the same token,
// or bot itself when it already talks to the official API.
func cloudBotFor(bot *telego.Bot) *telego.Bot {
	if strings.HasPrefix(bot.FileDownloadURL(""), cloudAPIURL+"/") {
		return bot
	}
	cloudBotOnce.Do(func() {
		b, err := telego.NewBot(bot.Token(), telego.WithAPIServer(cloudAPIURL), telego.WithDiscardLogger())
		if err != nil {
			logrus.WithError(err).Warn("Failed to create official Bot API client for avatars")
			return
		}
		cloudBot = b
	})
	if cloudBot == nil {
		return bot
	}
	return cloudBot
}

// avatarError is a fixed avatar lookup failure; errNoAvatar means the user
// has no visible profile photo.
type avatarError string

func (e avatarError) Error() string { return string(e) }

const errNoAvatar = avatarError("user has no visible profile photo")

func fetchAvatar(ctx context.Context, bot *telego.Bot, userID int64) (image.Image, error) {
	photos, err := bot.GetUserProfilePhotos(ctx, &telego.GetUserProfilePhotosParams{
		UserID: userID,
		Limit:  1,
	})
	if err != nil {
		return nil, err
	}
	if photos == nil || len(photos.Photos) == 0 || len(photos.Photos[0]) == 0 {
		return nil, errNoAvatar
	}

	// Pick a medium/small size (index 0 is typically 160x160, plenty for 49x49).
	file, err := bot.GetFile(ctx, &telego.GetFileParams{FileID: photos.Photos[0][0].FileID})
	if err != nil {
		return nil, err
	}
	if file == nil || file.FilePath == "" {
		return nil, avatarError("getFile returned no file path")
	}

	// A local Bot API server returns an absolute path on its own disk; it is
	// only readable when the bot shares that directory.
	if filepath.IsAbs(file.FilePath) {
		data, err := os.Open(file.FilePath)
		if err != nil {
			return nil, err
		}
		defer data.Close()
		return imaging.Decode(data)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bot.FileDownloadURL(file.FilePath), nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		// Not just err's string: for a raw net/http client (unlike telego's
		// API calls above) that's a *url.Error wrapping the full request
		// URL, which embeds the bot token (FileDownloadURL puts it in the
		// path). Keep the token out of logs regardless of log level.
		return nil, avatarError("avatar download request failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, avatarError("avatar download returned " + resp.Status)
	}
	return imaging.Decode(resp.Body)
}
