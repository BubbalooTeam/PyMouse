package scrobblecard

import (
	"context"
	"image"
	"net/http"
	"time"

	"github.com/disintegration/imaging"
	"github.com/mymmrac/telego"
)

// FetchAvatarForStyle only fetches the user's Telegram avatar for styles that
// display it (currently StyleNew).
func FetchAvatarForStyle(ctx context.Context, bot *telego.Bot, userID int64, style string) image.Image {
	if NormalizeStyle(style) != StyleNew {
		return nil
	}
	return FetchTelegramAvatar(ctx, bot, userID)
}

// FetchTelegramAvatar fetches the user's primary Telegram profile photo as an
// image.Image, returning nil if the user has no photo or the download fails.
func FetchTelegramAvatar(ctx context.Context, bot *telego.Bot, userID int64) image.Image {
	if bot == nil || userID == 0 {
		return nil
	}

	photos, err := bot.GetUserProfilePhotos(ctx, &telego.GetUserProfilePhotosParams{
		UserID: userID,
		Limit:  1,
	})
	if err != nil || photos == nil || len(photos.Photos) == 0 || len(photos.Photos[0]) == 0 {
		return nil
	}

	// Pick a medium/small size (index 0 is typically 160x160, plenty for 49x49).
	sizes := photos.Photos[0]
	file, err := bot.GetFile(ctx, &telego.GetFileParams{FileID: sizes[0].FileID})
	if err != nil || file == nil || file.FilePath == "" {
		return nil
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(bot.FileDownloadURL(file.FilePath))
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	img, err := imaging.Decode(resp.Body)
	if err != nil {
		return nil
	}
	return img
}
