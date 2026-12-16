// Package scrobblecard renders the "now playing" / "recent tracks" card image
// shared by the scrobbling integrations (Last.fm, ListenBrainz, ...). It knows
// nothing about any particular service's API — callers fetch the track data
// themselves and pass already-localized strings in.
package scrobblecard

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"pymouse/pymouse/assets"
	"pymouse/pymouse/config"

	"github.com/cavaliergopher/grab/v3"
	"github.com/disintegration/imaging"
	"github.com/fogleman/gg"
	"github.com/google/uuid"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// Fonts holds the bundled font paths (relative to pymouse/assets) used to
// render a card. Unicode/CJK are fallbacks for scripts the Latin fonts don't
// cover; either may be left empty to skip that fallback. Emoji is the optional
// color emoji font loaded from disk (see emoji.go).
type Fonts struct {
	OpenSans string
	// Rounded is SF Pro Rounded Semibold, the general-purpose face.
	Rounded string
	Arial   string
	// Unicode covers Latin/Cyrillic/Greek (used when text is non-ASCII
	// but contains no CJK characters).
	Unicode string
	// CJK covers Chinese/Japanese/Korean (and also Latin/Cyrillic,
	// so it is used alone when any CJK rune is present).
	CJK string
	// Emoji covers color emoji in titles/artists. Optional.
	Emoji string
}

// RecentEntry is one row of a DrawRecentScrobble list.
type RecentEntry struct {
	Track  string
	Artist string
	Image  string // album art URL; may be empty
	Now    bool   // currently playing -> shows the play glyph
	Loved  bool   // reserved for future use
}

// RecentOptions configures the "últimas faixas" card.
type RecentOptions struct {
	Username string
	Entries  []RecentEntry
	Fonts    Fonts
	Header   string // localized caption, e.g. "últimas faixas"
	Avatar   image.Image
	// Grab downloads album art. A client is created when nil.
	Grab *grab.Client
}

// CardStyle controls the visual treatment of now-listening cards.
// New is intentionally the default so existing callers get the new design.
type CardStyle string

const (
	StyleNew  CardStyle = "new"
	StyleNew2 CardStyle = "new-2"
	StyleOld  CardStyle = "old"
)

// Output size of every now-playing card. The original design is expressed in
// 600x250 logical units; CardWidth/CardHeight only scale it up for a crisp
// Telegram render.
const (
	CardWidth  = 1600
	CardHeight = 750

	designWidth  = 600.0
	designHeight = 250.0

	// The new layout maps x and y independently so every element keeps the
	// exact relative position it had in the original 600x250 design.
	cardScaleX = float64(CardWidth) / designWidth
	cardScaleY = float64(CardHeight) / designHeight

	// The legacy Old style is still drawn with one uniform scale (centered),
	// so its proportions are not distorted.
	legacyScale   = cardScaleX
	legacyOffsetY = (float64(CardHeight) - designHeight*legacyScale) / 2
)

func NormalizeStyle(style string) CardStyle {
	switch CardStyle(style) {
	case StyleNew2:
		return StyleNew2
	case StyleOld:
		return StyleOld
	default:
		return StyleNew
	}
}

// StatusEmoji returns the caption icon for a track card: none while it is
// playing now (the card itself says "is listening"), and a clock for the last
// scrobble.
func StatusEmoji(now bool) string {
	if now {
		return ""
	}
	return "🕒"
}

func loadFont(path string, size float64) font.Face {
	b, err := assets.ReadFile(path)
	if err != nil {
		panic(err)
	}

	ft, err := opentype.Parse(b)
	if err != nil {
		panic(err)
	}

	face, err := opentype.NewFace(ft, &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})

	if err != nil {
		panic(err)
	}

	return face
}

// pickTextColor returns white or black, whichever contrasts best with the
// mean luminance of the given region on the already-rendered background.
// Used so the track/artist copy stays readable on any cover — including a
// bright "no artwork" placeholder. Sampling is strided (every 2px); the
// region is small (~340x210).
func pickTextColor(img image.Image, region image.Rectangle) color.Color {
	bounds := img.Bounds()
	if !bounds.Intersect(region).Eq(region) {
		return color.White // defensive default on unexpected geometry
	}

	var sum uint64
	var n uint64
	for y := region.Min.Y; y < region.Max.Y; y += 2 {
		for x := region.Min.X; x < region.Max.X; x += 2 {
			r, g, b, _ := img.At(x, y).RGBA()
			// Rec. 601 luma, 8-bit range
			l := (299*uint64(r>>8) + 587*uint64(g>>8) + 114*uint64(b>>8)) / 1000
			sum += l
			n++
		}
	}
	if n == 0 {
		return color.White
	}

	luma := float64(sum) / float64(n) // 0..255
	if luma >= 128 {
		return color.Black // bright background -> dark text
	}
	return color.White // dark background -> light text
}

func darken(img image.Image, factor float64) image.Image {
	bounds := img.Bounds()
	dst := image.NewRGBA(bounds)

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()

			dst.Set(x, y, color.RGBA{
				R: uint8(float64(r>>8) * factor),
				G: uint8(float64(g>>8) * factor),
				B: uint8(float64(b>>8) * factor),
				A: uint8(a >> 8),
			})
		}
	}

	return dst
}

func checkUnicode(s string) bool {
	for _, r := range s {
		if r > 127 {
			return true
		}
	}

	return false
}

// containsCJK reports whether s contains any CJK ideograph, hiragana,
// katakana, hangul or CJK punctuation. These blocks are only covered by a
// dedicated CJK font (e.g. Noto Sans CJK), not by Latin/Cyrillic fonts.
func containsCJK(s string) bool {
	for _, r := range s {
		switch {
		case r >= 0x2E80 && r <= 0x9FFF: // CJK radicals + Kangxi + CJK ideographs
			return true
		case r >= 0xAC00 && r <= 0xD7AF: // Hangul Syllables
			return true
		case r >= 0xF900 && r <= 0xFAFF: // CJK Compatibility Ideographs
			return true
		case r >= 0xFF00 && r <= 0xFFEF: // Halfwidth/Fullwidth + Katakana
			return true
		case r >= 0x3000 && r <= 0x30FF: // CJK symbols + Hiragana + Katakana
			return true
		case r >= 0x3041 && r <= 0x309F: // Hiragana (redundant safety)
			return true
		case r >= 0xFF66 && r <= 0xFF9F: // Halfwidth Katakana
			return true
		}
	}

	return false
}

// DrawScrobble renders the now-playing card: cover art (or a blurred
// version of it as background), username, listening status, song/artist, and
// an optional "loved" row.
//
// downloadDir is the directory the cover art gets downloaded into (a
// service-specific subdirectory of config.DownloadPath, e.g. "lastfm" or
// "listenbrainz"). heartIconPath/lovedText are both optional — leave them
// empty to render the card without a loved row (used by services that don't
// expose per-track love/feedback state).
func DrawScrobble(
	glabClient *grab.Client,
	downloadDir string,
	imgURL string,
	songName string,
	artistName string,
	username string,
	listening string,
	loved bool,
	heartIconPath string,
	lovedText string,
	fonts Fonts,
) (string, error) {
	return DrawScrobbleWithStyle(glabClient, downloadDir, imgURL, songName, artistName, username, listening, loved, heartIconPath, lovedText, fonts, StyleNew)
}

// CardOptions configures style and optional user avatar for now-listening cards.
type CardOptions struct {
	Style  CardStyle
	Avatar image.Image
	// ShowCoverProvider draws the cover provider watermark (experiment
	// 2026-12-lc-provider-visible).
	ShowCoverProvider bool
	// Platform is the music service the card is for ("Last.fm",
	// "ListenBrainz", "stats.fm"), shown in the watermark.
	Platform string
	// SoundMatched tells whether the cover came from the sound-match search;
	// nil when the platform has no sound match.
	SoundMatched *bool
	// ProviderStatus is drawn beside the watermark: each provider tried and
	// its state when the cover is the placeholder, or whether each provider
	// has the cover otherwise. Empty for platforms without providers.
	ProviderStatus []string
}

// DrawScrobbleWithStyle is the style-aware entry point. Each style is kept
// behind this boundary so layout/colour/typography can evolve independently
// without changing the Last.fm, ListenBrainz, or stats.fm callers.
func DrawScrobbleWithStyle(
	glabClient *grab.Client,
	downloadDir string,
	imgURL string,
	songName string,
	artistName string,
	username string,
	listening string,
	loved bool,
	heartIconPath string,
	lovedText string,
	fonts Fonts,
	style CardStyle,
) (string, error) {
	return DrawScrobbleWithOptions(glabClient, downloadDir, imgURL, songName, artistName, username, listening, loved, heartIconPath, lovedText, fonts, CardOptions{Style: style})
}

// DrawScrobbleWithOptions renders the card using the provided CardOptions.
func DrawScrobbleWithOptions(
	glabClient *grab.Client,
	downloadDir string,
	imgURL string,
	songName string,
	artistName string,
	username string,
	listening string,
	loved bool,
	heartIconPath string,
	lovedText string,
	fonts Fonts,
	opts CardOptions,
) (string, error) {
	dc := gg.NewContext(CardWidth, CardHeight)

	resolvedStyle := NormalizeStyle(string(opts.Style))

	// background
	switch resolvedStyle {
	case StyleOld:
		dc.SetRGB255(25, 25, 25)
	case StyleNew2:
		dc.SetRGB255(12, 20, 30)
	default:
		dc.SetRGB255(18, 18, 18)
	}
	dc.Clear()

	if err := os.MkdirAll(downloadDir, 0755); err != nil {
		return "", err
	}

	// A failed download is not fatal: the card is drawn without the cover.
	imgPath := ""
	if req, reqErr := newCoverRequest(downloadDir, imgURL); reqErr != nil {
		fmt.Printf("Failed to create download request for scrobble image: %v\n", reqErr)
	} else if resp := glabClient.Do(req); resp.Err() != nil {
		fmt.Printf("Failed to download scrobble image: %v\n", resp.Err())
		_ = os.Remove(resp.Filename)
	} else {
		imgPath = resp.Filename
	}

	// New and New-2 share the same card; New-2 only uses a square album cover.
	if resolvedStyle == StyleNew || resolvedStyle == StyleNew2 {
		var coverImg image.Image
		if img, openErr := imaging.Open(imgPath); openErr == nil {
			coverImg = img
		}
		drawNewCard(dc, coverImg, opts.Avatar, songName, artistName, username, listening, fonts, resolvedStyle == StyleNew2)
		if opts.ShowCoverProvider {
			if opts.ShowCoverProvider {
				drawProviderWatermark(dc, imgURL, fonts, opts)
			}
		}
		return saveCardJPEG(dc, imgPath)
	}

	// Old is still laid out in 600x250 logical units; draw it through a
	// uniform scale (with the same vertical centering as the new design) so
	// every output is CardWidth x CardHeight. Background layers are painted
	// full-bleed first, outside the transform, so no bands appear at the
	// top/bottom of the taller output.
	var legacyImg image.Image
	if img, err := imaging.Open(imgPath); err == nil {
		legacyImg = img
	}

	if legacyImg != nil {
		// blurred bg (Old used to be a flat gray card)
		bg := darken(legacyImg, 0.7)
		bg = imaging.Blur(bg, 20*legacyScale)
		bg = imaging.Fill(bg, CardWidth, CardHeight, imaging.Center, imaging.Lanczos)
		dc.DrawImage(bg, 0, 0)
	}

	dc.Push()
	dc.Translate(0, legacyOffsetY)
	dc.Scale(legacyScale, legacyScale)

	if legacyImg != nil {
		if resolvedStyle == StyleOld {
			dc.SetRGB255(60, 60, 60)
			dc.DrawRectangle(23, 23, 204, 204)
			dc.Fill()
		}

		// original cover
		cover := imaging.Resize(legacyImg, 200, 200, imaging.Lanczos)
		dc.DrawImage(cover, 25, 25)
	}

	// Text sits in the right-hand half of the card. On bright covers (or the
	// default "no artwork" placeholder) the blurred background there can be
	// too light for the default white text. Pick the text colour based on
	// the mean luminance of the exact region the text will occupy: dark
	// background -> white text, bright background -> black text.
	// Geometry: every text element starts at x=248 and is capped at ~315px
	// wide; vertically they span y=25 (username top) to y=225 (loved bottom).
	// The legacy layout is drawn through the scale transform above, so the
	// sample region is converted to output pixels.
	textColor := pickTextColor(dc.Image(), scaleRect(image.Rect(238, 18, 573, 230)))

	// fonts
	openSans := loadFont(fonts.OpenSans, 19)
	rounded := loadFont(fonts.Rounded, 18)
	arial := loadFont(fonts.Arial, 21)
	arial23 := loadFont(fonts.Arial, 17)

	// Pan-Unicode fallbacks for non-Latin scripts.
	// The Latin-only fonts (SF Pro Rounded/OpenSans/Arial bundled here) do not
	// carry Cyrillic, Greek or CJK glyphs, so those runes render as
	// nothing. We swap in a font that actually covers the script:
	//   - any CJK rune  -> CJK font (also covers Latin/Cyrillic, so a
	//     mixed line like "愛 Love" still renders fully);
	//   - other non-ASCII (Cyrillic/Greek/etc.) -> Unicode font;
	//   - pure ASCII -> keep the original Latin font.
	var unicodeFace, unicodeFaceSm, cjkFace, cjkFaceSm font.Face
	if fonts.Unicode != "" {
		unicodeFace = loadFont(fonts.Unicode, 21)
		unicodeFaceSm = loadFont(fonts.Unicode, 17)
	}
	if fonts.CJK != "" {
		cjkFace = loadFont(fonts.CJK, 21)
		cjkFaceSm = loadFont(fonts.CJK, 17)
	}

	songFont := arial
	switch {
	case containsCJK(songName) && cjkFace != nil:
		songFont = cjkFace
	case checkUnicode(songName) && unicodeFace != nil:
		songFont = unicodeFace
	}

	artistFont := arial23
	switch {
	case containsCJK(artistName) && cjkFaceSm != nil:
		artistFont = cjkFaceSm
	case checkUnicode(artistName) && unicodeFaceSm != nil:
		artistFont = unicodeFaceSm
	}

	dc.SetColor(textColor)
	emoji := emojiFor(fonts.Emoji)

	// username
	drawRichAnchored(dc, username, rounded, emoji, 18, 248, 42, 0, 250)

	// listening (a locale may break the playcount onto a smaller second line)
	statusLines := splitListeningLines(listening)
	drawRichAnchored(dc, statusLines[0], openSans, emoji, 19, 248, 77, 0, 0)
	if len(statusLines) > 1 {
		drawRichAnchored(dc, statusLines[1], arial23, emoji, 17, 248, 95, 0, 0)
	}

	// song
	drawRichAnchored(dc, songName, songFont, emoji, 21, 248, 140, 0, 315)

	// artist
	drawRichAnchored(dc, artistName, artistFont, emoji, 17, 248, 175, 0, 315)

	// loved
	if loved && heartIconPath != "" {
		if heartBytes, err := assets.ReadFile(heartIconPath); err == nil {
			if heart, derr := imaging.Decode(bytes.NewReader(heartBytes)); derr == nil {
				heart = imaging.Resize(heart, 25, 25, imaging.Lanczos)
				dc.DrawImage(heart, 248, 190)
			}
		}

		dc.SetFontFace(arial23)
		dc.DrawString(
			lovedText,
			278,
			210,
		)
	}

	dc.Pop()

	drawProviderWatermark(dc, imgURL, fonts, opts)
	return saveCardJPEG(dc, imgPath)
}

// scaleRect maps a rectangle from the 600x250 legacy design space to the final
// card image (uniform scale + vertical centering).
func scaleRect(r image.Rectangle) image.Rectangle {
	return image.Rect(
		int(float64(r.Min.X)*legacyScale),
		int(float64(r.Min.Y)*legacyScale+legacyOffsetY),
		int(float64(r.Max.X)*legacyScale),
		int(float64(r.Max.Y)*legacyScale+legacyOffsetY),
	)
}

// newCoverRequest builds a download request for a cover image with a unique
// local filename. Cover URLs often share the same file name (every Deezer
// cover ends in "500x500-...jpg"), and grab would otherwise try to resume or
// reuse a leftover file with that name: failing with "bad content length",
// or silently drawing the wrong cover.
func newCoverRequest(downloadDir, imgURL string) (*grab.Request, error) {
	ext := ".img"
	if u, err := url.Parse(imgURL); err == nil {
		if e := strings.ToLower(path.Ext(u.Path)); e != "" && len(e) <= 5 {
			ext = e
		}
	}
	req, err := grab.NewRequest(filepath.Join(downloadDir, uuid.NewString()+ext), imgURL)
	if err != nil {
		return nil, err
	}
	req.NoResume = true
	return req, nil
}

func saveCardJPEG(dc *gg.Context, downloadedCoverPath string) (string, error) {
	filename := uuid.NewString() + ".jpg"

	out, err := os.Create(filename)
	if err != nil {
		return "", err
	}
	defer out.Close()

	if err := jpeg.Encode(out, dc.Image(), &jpeg.Options{Quality: 95}); err != nil {
		return "", err
	}

	_ = os.Remove(downloadedCoverPath)
	return filename, nil
}

var supernovaRegex = regexp.MustCompile(`(?i)\bsupernova\s+ent\b`)

// processArtists removes "Supernova ENT" (case-insensitive) from the visual
// artist list while preserving order and returning whether the Supernova label
// should be displayed.
func processArtists(artistName string) (string, bool) {
	hasSupernova := supernovaRegex.MatchString(artistName)
	if !hasSupernova {
		return artistName, false
	}

	parts := strings.Split(artistName, ",")
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(supernovaRegex.ReplaceAllString(part, ""))
		if trimmed != "" {
			clean = append(clean, trimmed)
		}
	}
	return strings.Join(clean, ", "), true
}

// faceSupportsText reports whether every rune in s has a glyph in face. This
// keeps accented Latin (very common in track titles) on SF Pro Rounded instead
// of unnecessarily falling back to a pan-Unicode font.
func faceSupportsText(face font.Face, s string) bool {
	ot, ok := face.(*opentype.Face)
	if !ok || ot == nil {
		return true
	}
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if _, _, ok := ot.GlyphBounds(r); !ok {
			return false
		}
	}
	return true
}

// pickFace prefers primary when it actually covers the text, then the
// pan-Unicode fallback, then CJK. This is what keeps accented titles on the
// design font while still rendering Cyrillic/Greek/CJK.
func pickFace(text string, primary, unicodeFace, cjkFace font.Face) font.Face {
	candidates := []font.Face{primary, unicodeFace, cjkFace}
	for _, face := range candidates {
		if face != nil && faceSupportsText(face, text) {
			return face
		}
	}
	for _, face := range candidates {
		if face != nil {
			return face
		}
	}
	return primary
}

// progressiveBlurBackground blends a lightly blurred top edge (sigma 3.35,
// matching Figma Start=6.7) into a heavily blurred lower region (sigma 26.25,
// matching Figma End=52.5) over the top ~54% of the card. Sigmas scale with
// the output resolution.
func progressiveBlurBackground(coverImg image.Image, w, h int) *image.NRGBA {
	base := imaging.Fill(coverImg, w, h, imaging.Center, imaging.Lanczos)
	s := float64(w) / designWidth
	startBlur := imaging.Blur(base, 3.35*s)
	endBlur := imaging.Blur(base, 26.25*s)

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	endY := float64(h) * 0.54
	for y := 0; y < h; y++ {
		t := float64(y) / endY
		if t > 1 {
			t = 1
		}
		inv := 1 - t
		for x := 0; x < w; x++ {
			c0 := startBlur.NRGBAAt(x, y)
			c1 := endBlur.NRGBAAt(x, y)
			out.SetNRGBA(x, y, color.NRGBA{
				R: uint8(float64(c0.R)*inv + float64(c1.R)*t + 0.5),
				G: uint8(float64(c0.G)*inv + float64(c1.G)*t + 0.5),
				B: uint8(float64(c0.B)*inv + float64(c1.B)*t + 0.5),
				A: 255,
			})
		}
	}
	return out
}

// splitListeningLines splits a localized listening status into at most two
// lines, trimming the whitespace around each one. Locales insert a "\n" before
// the optional playcount so the card can render it as a smaller second line
// instead of truncating the whole status.
func splitListeningLines(text string) []string {
	parts := strings.SplitN(text, "\n", 2)
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
	}
	if len(parts) > 1 && parts[1] == "" {
		return parts[:1]
	}
	return parts
}

func drawNewCard(
	dc *gg.Context,
	coverImg image.Image,
	avatarImg image.Image,
	songName string,
	artistName string,
	username string,
	listening string,
	fonts Fonts,
	squareCover bool,
) {
	const (
		titleBoldPath  = "fonts/SF-Pro-Rounded-Bold.otf"
		titleHeavyPath = "fonts/SF-Pro-Rounded-Heavy.otf"
	)

	sx := cardScaleX
	sy := cardScaleY

	// 1. Background: progressive blur (Start 6.7 -> End 52.5) + 26% black overlay.
	if coverImg != nil {
		dc.DrawImage(progressiveBlurBackground(coverImg, CardWidth, CardHeight), 0, 0)
	}
	dc.SetRGBA255(0, 0, 0, 66)
	dc.DrawRectangle(0, 0, CardWidth, CardHeight)
	dc.Fill()

	// 2. Fonts: SF Pro Rounded Heavy (93% opacity) & Bold (38% opacity for
	// status). Sizes are the original 600x250 design values scaled to the
	// output.
	emoji := emojiFor(fonts.Emoji)
	heavyUser := loadFont(titleHeavyPath, 21*sx)
	boldStatus := loadFont(titleBoldPath, 16*sx)
	smallStatus := loadFont(titleBoldPath, 12*sx)
	heavyTitle := loadFont(titleHeavyPath, 23*sx)
	heavyArtists := loadFont(titleHeavyPath, 16.5*sx)

	var uniTitle, uniSub, cjkTitle, cjkSub font.Face
	var uniStatusSm, cjkStatusSm font.Face
	if fonts.Unicode != "" {
		uniTitle = loadFont(fonts.Unicode, 23*sx)
		uniSub = loadFont(fonts.Unicode, 16.5*sx)
		uniStatusSm = loadFont(fonts.Unicode, 12*sx)
	}
	if fonts.CJK != "" {
		cjkTitle = loadFont(fonts.CJK, 23*sx)
		cjkSub = loadFont(fonts.CJK, 16.5*sx)
		cjkStatusSm = loadFont(fonts.CJK, 12*sx)
	}

	// 3. Album cover: (43, 35), rx=26, object-fit: cover. New uses a 306x148
	// landscape crop; New-2 keeps the same left/top position but uses a square
	// (148x148) and contains the image instead of center-cropping it.
	coverX := 43 * sx
	coverY := 35 * sy
	coverRadius := 26 * sx
	if squareCover {
		// Keep the square cover's bottom aligned with the landscape cover, so
		// the title/artist lines stay exactly where they were.
		side := 148 * sy
		drawCoverArt(dc, coverImg, coverX, coverY, side, side, coverRadius, true)
	} else {
		coverW := float64(int(math.Round(306 * sx)))
		coverH := float64(int(math.Round(148 * sy)))
		drawCoverArt(dc, coverImg, coverX, coverY, coverW, coverH, coverRadius, false)
	}

	// 4. Avatar: (518.5, 36), 49x49, rx=15.21, object-fit: cover. When the user
	// has no profile photo, draw a Telegram-style initial instead of a person
	// icon.
	avatarSize := 49 * sx
	avatarX := 518.5 * sx
	avatarY := 36 * sy
	avatarRadius := 15.21 * sx
	if avatarImg != nil {
		size := int(math.Round(avatarSize))
		avatar := imaging.Fill(avatarImg, size, size, imaging.Center, imaging.Lanczos)
		dc.DrawRoundedRectangle(avatarX, avatarY, avatarSize, avatarSize, avatarRadius)
		dc.Clip()
		dc.DrawImage(avatar, int(math.Round(avatarX)), int(math.Round(avatarY)))
		dc.ResetClip()
	} else {
		drawAvatarInitial(dc, username, avatarX, avatarY, avatarSize, avatarRadius, fonts)
	}

	// Username (top-right, right-aligned at x=506, y=60, Heavy 93%).
	dc.SetRGBA255(255, 255, 255, 237)
	drawRichAnchored(dc, username, pickFace(username, heavyUser, uniTitle, cjkTitle), emoji, 21*sx, 506*sx, 60*sy, 1, 145*sx)

	// Listening status (below username, right-aligned at x=506, y=76, Bold 38%).
	// The design uses lowercase copy with no trailing period. Translations put
	// the optional playcount on its own line (e.g. "está ouvindo\npela 10ª
	// vez"), drawn smaller right below the status so it never gets truncated.
	statusText := strings.ToLower(strings.TrimRight(strings.TrimSpace(listening), "."))
	statusLines := splitListeningLines(statusText)
	dc.SetRGBA255(255, 255, 255, 97)
	drawRichAnchored(dc, statusLines[0], pickFace(statusLines[0], boldStatus, uniSub, cjkSub), emoji, 16*sx, 506*sx, 76*sy, 1, 145*sx)
	if len(statusLines) > 1 {
		drawRichAnchored(dc, statusLines[1], pickFace(statusLines[1], smallStatus, uniStatusSm, cjkStatusSm), emoji, 12*sx, 506*sx, 91*sy, 1, 145*sx)
	}

	// Supernova ENT conditional extraction.
	displayArtists, showSupernova := processArtists(artistName)

	// Track title (below cover, x=43, y=209, Heavy 93%). Emoji get rendered
	// from the color emoji font so titles like "🎵 Song" keep their glyphs.
	dc.SetRGBA255(255, 255, 255, 237)
	drawRichAnchored(dc, songName, pickFace(songName, heavyTitle, uniTitle, cjkTitle), emoji, 23*sx, 43*sx, 209*sy, 0, 524*sx)

	// Artists (below title, x=43, y=226, same muted colour as the status line).
	artistsMaxW := 524 * sx
	if showSupernova {
		artistsMaxW = 415 * sx
	}
	dc.SetRGBA255(255, 255, 255, 97)
	drawRichAnchored(dc, displayArtists, pickFace(displayArtists, heavyArtists, uniSub, cjkSub), emoji, 16.5*sx, 43*sx, 226*sy, 0, artistsMaxW)

	// Conditional Supernova wordmark (bottom-right), only when the artist list
	// contains "Supernova Ent" (case-insensitive). It is an SVG asset, not text.
	if showSupernova {
		dc.SetRGBA255(255, 255, 255, 237)
		drawSVGPath(dc, "icons/supernova/supernova.svg", 900, 900, 567*sx, 226*sy, 21*sy)
	}
}

// avatarInitial returns the first rune of username uppercased, or "?" when the
// username is empty.
func avatarInitial(username string) string {
	for _, r := range strings.TrimSpace(username) {
		return string(unicode.ToUpper(r))
	}
	return "?"
}

// drawCoverArt draws a rounded cover image. When contain is true the whole
// image is fitted inside the box (no center-crop, transparent/letterboxed
// areas get a subtle backdrop); otherwise it is cropped to fill the box.
func drawCoverArt(dc *gg.Context, img image.Image, x, y, w, h, radius float64, contain bool) {
	dc.DrawRoundedRectangle(x, y, w, h, radius)
	dc.Clip()

	dc.SetRGBA255(255, 255, 255, 22)
	dc.DrawRectangle(x, y, w, h)
	dc.Fill()

	if img != nil {
		if contain {
			fit := imaging.Fit(img, int(math.Round(w)), int(math.Round(h)), imaging.Lanczos)
			dx := x + (w-float64(fit.Bounds().Dx()))/2
			dy := y + (h-float64(fit.Bounds().Dy()))/2
			dc.DrawImage(fit, int(math.Round(dx)), int(math.Round(dy)))
		} else {
			fill := imaging.Fill(img, int(math.Round(w)), int(math.Round(h)), imaging.Center, imaging.Lanczos)
			dc.DrawImage(fill, int(math.Round(x)), int(math.Round(y)))
		}
	}

	dc.ResetClip()
}

// drawAvatarInitial renders the fallback avatar used when the user has no
// profile photo: a translucent rounded tile (same tint as the empty album
// placeholder) with the first initial centred in SF Pro Rounded Black.
func drawAvatarInitial(
	dc *gg.Context,
	username string,
	x, y, size, radius float64,
	fonts Fonts,
) {
	dc.SetRGBA255(255, 255, 255, 22)
	dc.DrawRoundedRectangle(x, y, size, size, radius)
	dc.Fill()

	initial := avatarInitial(username)
	initialSize := size * 0.48
	face := loadFont("fonts/SF-Pro-Rounded-Black.otf", initialSize)

	var uniFace, cjkFace font.Face
	if fonts.Unicode != "" {
		uniFace = loadFont(fonts.Unicode, initialSize)
	}
	if fonts.CJK != "" {
		cjkFace = loadFont(fonts.CJK, initialSize)
	}

	dc.SetRGBA255(255, 255, 255, 255)
	face = pickFace(initial, face, uniFace, cjkFace)
	dc.SetFontFace(face)

	// Centre on the glyph's ink box (not its advance width) so the initial sits
	// optically in the middle of the tile for every letter.
	bounds, _ := font.BoundString(face, initial)
	cx := x + size/2
	cy := y + size/2
	baselineX := cx - float64(bounds.Min.X.Round()+bounds.Max.X.Round())/2
	baselineY := cy - float64(bounds.Min.Y.Round()+bounds.Max.Y.Round())/2
	dc.DrawString(initial, baselineX, baselineY)
}

// DrawRecentScrobble renders the "últimas faixas" list: the user's recent
// albums as a heavily blurred, stacked backdrop, with a rounded avatar and one
// row per track (rank, cover, title, artist). A now-playing row keeps its
// numeric rank and gets a small play glyph, matching the current design.
func DrawRecentScrobble(downloadDir string, opts RecentOptions) (string, error) {
	if err := os.MkdirAll(downloadDir, 0755); err != nil {
		return "", err
	}

	const (
		designW   = 600.0
		rowH      = 45.0
		headerH   = 92.0
		bottomPad = 23.0
		// Covers behind the list: three 600x93 strips at these design-space
		// y offsets (from the reference SVG).
		stripH = 93.0
	)
	entries := opts.Entries
	if len(entries) == 0 {
		return "", fmt.Errorf("no recent entries to draw")
	}

	designH := headerH + rowH*float64(len(entries)) + bottomPad
	scale := float64(CardWidth) / designW
	width := CardWidth
	height := int(math.Round(designH * scale))
	sx := scale

	dc := gg.NewContext(width, height)
	dc.SetRGB255(18, 18, 18)
	dc.Clear()

	// Album art is used both for the row thumbnails and the blurred backdrop.
	client := opts.Grab
	if client == nil {
		client = grab.NewClient()
	}
	covers := make([]image.Image, len(entries))
	byURL := make(map[string]image.Image, len(entries))
	for i, e := range entries {
		if e.Image == "" {
			continue
		}
		if img, ok := byURL[e.Image]; ok {
			covers[i] = img
			continue
		}
		req, err := newCoverRequest(downloadDir, e.Image)
		if err != nil {
			continue
		}
		resp := client.Do(req)
		if resp.Err() != nil {
			_ = os.Remove(resp.Filename)
			continue
		}
		img, err := imaging.Open(resp.Filename)
		_ = os.Remove(resp.Filename)
		if err != nil {
			continue
		}
		covers[i] = img
		byURL[e.Image] = img
	}
	coverAt := func(i int) image.Image {
		return covers[i%len(covers)]
	}

	// 1. Backdrop: three album-cover strips stacked over the top 250 design
	// units, then blurred. Rows 1-3 map to the first three covers; when there
	// are fewer, the same image is reused. Taller lists extend the last strip.
	dc.SetRGB255(30, 30, 34)
	dc.DrawRectangle(0, 0, float64(width), float64(height))
	dc.Fill()
	strips := []struct {
		img    image.Image
		y      float64
		height float64
	}{
		{coverAt(0), 0, stripH},
		{coverAt(minInt(1, len(covers)-1)), 157, math.Max(stripH, designH-157)},
		{coverAt(minInt(2, len(covers)-1)), 92, stripH},
	}
	// Draw in the same order as the SVG: top strip, bottom strip, then the
	// middle strip on top of both overlaps.
	for _, s := range strips {
		if s.img == nil {
			continue
		}
		sh := int(math.Round(s.height * scale))
		sw := width
		if sh < 1 {
			sh = 1
		}
		strip := imaging.Fill(s.img, sw, sh, imaging.Center, imaging.Lanczos)
		dc.DrawImage(strip, 0, int(math.Round(s.y*scale)))
	}
	blurred := imaging.Blur(dc.Image(), 26.25*scale)
	dc.DrawImage(blurred, 0, 0)

	// 26% black overlay, as in the reference.
	dc.SetRGBA255(0, 0, 0, 66)
	dc.DrawRectangle(0, 0, float64(width), float64(height))
	dc.Fill()

	// 2. Header: avatar at (33,27), 49x49, rx=15.21; username and caption at
	// x=95, baselines 52 and 68.
	emoji := emojiFor(opts.Fonts.Emoji)
	heavyUser := loadFont("fonts/SF-Pro-Rounded-Heavy.otf", 21*sx)
	// Heavy is the primary face (titles, username, rank); Bold carries the
	// secondary copy (caption, artist).
	captionFace := loadFont("fonts/SF-Pro-Rounded-Bold.otf", 17.5*sx)

	var uniTitle, uniSub, cjkTitle, cjkSub font.Face
	if opts.Fonts.Unicode != "" {
		uniTitle = loadFont(opts.Fonts.Unicode, 17*sx)
		uniSub = loadFont(opts.Fonts.Unicode, 13.5*sx)
	}
	if opts.Fonts.CJK != "" {
		cjkTitle = loadFont(opts.Fonts.CJK, 17*sx)
		cjkSub = loadFont(opts.Fonts.CJK, 13.5*sx)
	}

	avatarX := 33 * sx
	avatarY := 27 * sx
	avatarSize := 49.01 * sx
	avatarRadius := 15.21 * sx
	if opts.Avatar != nil {
		size := int(math.Round(avatarSize))
		avatar := imaging.Fill(opts.Avatar, size, size, imaging.Center, imaging.Lanczos)
		dc.DrawRoundedRectangle(avatarX, avatarY, avatarSize, avatarSize, avatarRadius)
		dc.Clip()
		dc.DrawImage(avatar, int(math.Round(avatarX)), int(math.Round(avatarY)))
		dc.ResetClip()
	} else {
		drawAvatarInitial(dc, opts.Username, avatarX, avatarY, avatarSize, avatarRadius, opts.Fonts)
	}

	headerX := 95 * sx
	headerMax := 470 * sx
	dc.SetRGBA255(255, 255, 255, 237)
	drawRichAnchored(dc, opts.Username, pickFace(opts.Username, heavyUser, uniTitle, cjkTitle), emoji, 21*sx, headerX, 52*sx, 0, headerMax)
	dc.SetRGBA255(255, 255, 255, 105)
	drawRichAnchored(dc, opts.Header, pickFace(opts.Header, captionFace, uniSub, cjkSub), emoji, 17.5*sx, headerX, 68*sx, 0, headerMax)

	// 3. Rows. Rank right-aligned at x=67, cover at x=95 (29x29, rx=7), text
	// starting at x=137.5. Title baseline = rowTop+15.5, artist = rowTop+28.5.
	heavyTitle := loadFont("fonts/SF-Pro-Rounded-Heavy.otf", 17*sx)
	boldArtist := loadFont("fonts/SF-Pro-Rounded-Bold.otf", 13.5*sx)
	rankFace := loadFont("fonts/SF-Pro-Rounded-Heavy.otf", 24*sx)
	textX := 137.5 * sx
	textMax := 400 * sx

	for i, e := range entries {
		rowTop := headerH + rowH*float64(i)
		rowY := rowTop * scale

		// Rank numeral (35% white).
		dc.SetRGBA255(255, 255, 255, 89)
		dc.SetFontFace(rankFace)
		dc.DrawStringAnchored(strconv.Itoa(i+1)+".", 67*sx, (rowTop+23.16)*scale, 1, 0)

		// Cover thumbnail.
		drawCoverArt(dc, covers[i], 95*sx, rowY, 29*sx, 29*sx, 7*sx, false)

		// Title (Heavy, 93% white).
		dc.SetRGBA255(255, 255, 255, 237)
		drawRichAnchored(dc, e.Track, pickFace(e.Track, heavyTitle, uniTitle, cjkTitle), emoji, 17*sx, textX, (rowTop+15.5)*scale, 0, textMax)

		// Artist (Bold, ~42% white).
		dc.SetRGBA255(255, 255, 255, 105)
		drawRichAnchored(dc, e.Artist, pickFace(e.Artist, boldArtist, uniSub, cjkSub), emoji, 13.5*sx, textX, (rowTop+28.5)*scale, 0, textMax)

		// Now-playing marker: small play glyph at the right edge.
		if e.Now {
			drawPlayIcon(dc, 547.5*sx, (rowTop+5.16)*scale, 17*sx)
		}
	}

	filename := downloadDir + "/" + uuid.NewString() + ".jpg"
	out, err := os.Create(filename)
	if err != nil {
		return "", err
	}
	defer out.Close()
	if err := jpeg.Encode(out, dc.Image(), &jpeg.Options{Quality: 95}); err != nil {
		return "", err
	}
	return filename, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// drawPlayIcon paints the small "now playing" triangle used at the right edge
// of a recent-track row. A vector glyph keeps it crisp and independent from the
// optional color-emoji font.
func drawPlayIcon(dc *gg.Context, x, y, size float64) {
	dc.SetRGBA255(255, 255, 255, 150)
	dc.MoveTo(x+size*0.18, y+size*0.08)
	dc.LineTo(x+size*0.88, y+size*0.5)
	dc.LineTo(x+size*0.18, y+size*0.92)
	dc.ClosePath()
	dc.Fill()
}

// TopEntry is one ranked row of a DrawTopList leaderboard.
type TopEntry struct {
	Label     string // track/artist/album/genre name
	Secondary string // artist, for tracks/albums; "" for an artist/genre-only list
	Streams   int64
}

// DrawTopList renders a ranked "top N" leaderboard (top tracks/artists/
// albums/genres for some time range): same dark card as DrawRecentScrobble,
// each row "N. Label — Secondary" on the left and its stream count
// right-aligned.
func DrawTopList(
	downloadDir string,
	username string,
	entries []TopEntry,
	fonts Fonts,
	header string,
) (string, error) {
	if err := os.MkdirAll(downloadDir, 0755); err != nil {
		return "", err
	}

	const (
		width      = 600
		rowH       = 38
		headerH    = 95 // leaves a gap below the header text (subtitle at y=62)
		marginX    = 30.0
		countX     = 570.0 // right edge the stream count is anchored to
		labelMaxPx = 440.0 // truncate width for "N. label — secondary", leaves room for the count
	)
	height := headerH + rowH*len(entries) + 20

	dc := gg.NewContext(width, height)
	dc.SetRGB255(18, 18, 18)
	dc.Clear()

	emoji := emojiFor(fonts.Emoji)
	heavy := loadFont("fonts/SF-Pro-Rounded-Heavy.otf", 22)
	rowFace := loadFont("fonts/SF-Pro-Rounded-Regular.otf", 18)

	var uniFace, cjkFace font.Face
	if fonts.Unicode != "" {
		uniFace = loadFont(fonts.Unicode, 18)
	}
	if fonts.CJK != "" {
		cjkFace = loadFont(fonts.CJK, 18)
	}

	dc.SetColor(color.White)
	drawRichAnchored(dc, username, pickFace(username, heavy, uniFace, cjkFace), emoji, 22, marginX, 40, 0, 0)

	dc.SetRGB255(170, 170, 170)
	drawRichAnchored(dc, header, pickFace(header, rowFace, uniFace, cjkFace), emoji, 18, marginX, 62, 0, 0)
	dc.SetColor(color.White)

	for i, e := range entries {
		y := float64(headerH + i*rowH)

		label := fmt.Sprintf("%d. %s", i+1, e.Label)
		if e.Secondary != "" {
			label += " — " + e.Secondary
		}

		drawRichAnchored(dc, label, pickFace(label, rowFace, uniFace, cjkFace), emoji, 18, marginX, y, 0, labelMaxPx)
		dc.SetFontFace(rowFace)
		dc.DrawStringAnchored(formatStreams(e.Streams), countX, y-6, 1, 0)
	}

	filename := downloadDir + "/" + uuid.NewString() + ".jpg"
	out, err := os.Create(filename)
	if err != nil {
		return "", err
	}
	defer out.Close()
	if err := jpeg.Encode(out, dc.Image(), &jpeg.Options{Quality: 95}); err != nil {
		return "", err
	}
	return filename, nil
}

func formatStreams(n int64) string {
	return fmt.Sprintf("%d", n)
}

// ScrobbleDir returns the config.DownloadPath subdirectory a service should
// download its cover art into.
func ScrobbleDir(service string) string {
	return fmt.Sprintf("%s/%s", config.DownloadPath, service)
}
