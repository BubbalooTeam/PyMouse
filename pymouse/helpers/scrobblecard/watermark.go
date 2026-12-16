package scrobblecard

import (
	"net/url"
	"strings"

	"github.com/fogleman/gg"
)

// coverProviders maps cover art hosts (matched as a suffix of the URL host)
// to a readable provider name.
var coverProviders = []struct{ host, name string }{
	{"coverartarchive.org", "Cover Art Archive"},
	{"archive.org", "Cover Art Archive"},
	{"dzcdn.net", "Deezer"},
	{"deezer.com", "Deezer"},
	{"mzstatic.com", "iTunes"},
	{"apple.com", "iTunes"},
	{"scdn.co", "Spotify"},
	{"spotifycdn.com", "Spotify"},
	{"last.fm", "Last.fm"},
	{"lastfm.freetls.fastly.net", "Last.fm"},
	{"stats.fm", "stats.fm"},
	{"statsfm.com", "stats.fm"},
	{"ytimg.com", "YouTube"},
	{"img.youtube.com", "YouTube"},
	{"telegra.ph", "Placeholder"},
}

// CoverProvider returns the name of the service hosting the cover art URL,
// or the URL host itself when it is not a known provider.
func CoverProvider(imgURL string) string {
	u, err := url.Parse(imgURL)
	if err != nil || u.Hostname() == "" {
		return "Unknown"
	}
	host := strings.ToLower(u.Hostname())
	for _, p := range coverProviders {
		if host == p.host || strings.HasSuffix(host, "."+p.host) {
			return p.name
		}
	}
	return strings.TrimPrefix(host, "www.")
}

// drawProviderWatermark writes, in the top-left corner like the
// "Unregistered HyperCam 2" watermark:
//
//	Cover provider: Deezer
//	Platform: ListenBrainz
//	Sound match: used
//
// Only drawn for users with the 2026-12-lc-provider-visible experiment on
// (CardOptions.ShowCoverProvider).
func drawProviderWatermark(dc *gg.Context, imgURL string, fonts Fonts, opts CardOptions) {
	if fonts.Arial == "" {
		return
	}
	face := loadFont(fonts.Arial, 26)
	if face == nil {
		return
	}
	lines := []string{"Cover provider: " + CoverProvider(imgURL)}
	if opts.Platform != "" {
		lines = append(lines, "Platform: "+opts.Platform)
	}
	switch {
	case opts.SoundMatched == nil:
		lines = append(lines, "Sound match: not available")
	case *opts.SoundMatched:
		lines = append(lines, "Sound match: used")
	default:
		lines = append(lines, "Sound match: not used")
	}

	dc.SetFontFace(face)
	const left, top, lineHeight, columnGap = 12.0, 34.0, 30.0, 48.0
	drawWatermarkColumn(dc, lines, left, top, lineHeight)

	// Provider status column, beside the main one.
	if len(opts.ProviderStatus) > 0 {
		width := 0.0
		for _, line := range lines {
			if w, _ := dc.MeasureString(line); w > width {
				width = w
			}
		}
		heading := "Has the cover:"
		if CoverProvider(imgURL) == "Placeholder" {
			heading = "Tried:"
		}
		column := append([]string{heading}, opts.ProviderStatus...)
		drawWatermarkColumn(dc, column, left+width+columnGap, top, lineHeight)
	}
}

func drawWatermarkColumn(dc *gg.Context, lines []string, x, top, lineHeight float64) {
	for i, text := range lines {
		y := top + float64(i)*lineHeight
		// Dark shadow so it stays readable on light covers.
		dc.SetRGBA(0, 0, 0, 0.6)
		dc.DrawString(text, x+2, y+2)
		dc.SetRGB(1, 1, 1)
		dc.DrawString(text, x, y)
	}
}
