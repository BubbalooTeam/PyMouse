package medias

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"pymouse/pymouse/modules/medialib"
	"pymouse/pymouse/modules/medias/instagram"
	"pymouse/pymouse/modules/medias/tiktok"
)

// DownloadParam configures a single DownloadMedia call.
type DownloadParam func(*downloadOptions)

type downloadOptions struct {
	mode       string // "video" or "audio"
	resolution string
}

// WithMode sets the download mode ("video" or "audio").
func WithMode(mode string) DownloadParam {
	return func(o *downloadOptions) { o.mode = mode }
}

// WithResolution sets the requested video resolution (e.g. "720", "1080").
func WithResolution(resolution string) DownloadParam {
	return func(o *downloadOptions) { o.resolution = resolution }
}

// DownloadMedia is a single entry point for downloading media from supported
// platforms (TikTok, Instagram). It dispatches to the platform-specific
// downloader based on the URL host and returns a shared medialib.Download.
//
// Instagram is downloaded anonymously — no cookies are required or used.
//
// Example:
//
//	dl, err := DownloadMedia(ctx, url, WithMode("video"), WithResolution("720"))
func DownloadMedia(ctx context.Context, rawURL string, params ...DownloadParam) (*medialib.Download, error) {
	opts := downloadOptions{mode: "video", resolution: "720"}
	for _, p := range params {
		p(&opts)
	}

	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("invalid URL: %q", rawURL)
	}
	host := strings.ToLower(parsed.Host)
	host = strings.TrimPrefix(host, "www.")

	switch {
	case strings.Contains(host, "tiktok.com"):
		return tiktok.DownloadPost(ctx, rawURL)
	case strings.Contains(host, "instagram.com"):
		return instagram.DownloadPost(ctx, rawURL)
	default:
		return nil, fmt.Errorf("unsupported platform for URL: %q", rawURL)
	}
}
