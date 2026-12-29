// Package stickers lets a user copy stickers, photos, videos and GIFs into personal
// sticker packs tracked by the bot, modeled after PyKorone's stickers module
// (github.com/HitaloM/PyKorone) for usability, but kept to PyMouse's usual
// plain-text command style: no inline keyboards or special messages, and
// pack bookkeeping lives on the "users" collection (models.StickerPack)
// instead of a dedicated table.
//
// Existing stickers are copied by file ID; photos and short videos/GIFs are converted.
package stickers

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"pymouse/pymouse/config"
	"pymouse/pymouse/database/models"
	"pymouse/pymouse/database/repositories"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	"github.com/google/uuid"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	"github.com/mymmrac/telego/telegoutil"
)

const (
	defaultEmoji   = "🤔"
	maxStickerSide = 512
)

type stealPackChoice struct {
	userID                     int64
	chatID                     int64
	messageID                  int
	packID, title, botUsername string
	stickers                   []telego.Sticker
	remaining                  int
	packs                      []models.StickerPack
}

var stealPackChoices = struct {
	sync.Mutex
	items map[string]stealPackChoice
}{items: make(map[string]stealPackChoice)}

func storeStealPackChoice(key string, choice stealPackChoice) {
	stealPackChoices.Lock()
	stealPackChoices.items[key] = choice
	stealPackChoices.Unlock()
	time.AfterFunc(10*time.Minute, func() { stealPackChoices.Lock(); delete(stealPackChoices.items, key); stealPackChoices.Unlock() })
}

func takeStealPackChoice(key string) (stealPackChoice, bool) {
	stealPackChoices.Lock()
	defer stealPackChoices.Unlock()
	choice, ok := stealPackChoices.items[key]
	delete(stealPackChoices.items, key)
	return choice, ok
}

func getStealPackChoice(key string) (stealPackChoice, bool) {
	stealPackChoices.Lock()
	defer stealPackChoices.Unlock()
	choice, ok := stealPackChoices.items[key]
	return choice, ok
}

// downloadDir is the local scratch directory for sticker media, cleaned up
// right after each command.
func downloadDir() string {
	return filepath.Join(config.DownloadPath, "stickers")
}

func packURL(packID string) string {
	return "https://t.me/addstickers/" + packID
}

// normalizePackTitle trims and bounds a user-supplied pack title to
// Telegram's 1-64 character limit for sticker set titles.
func normalizePackTitle(title string) string {
	title = strings.TrimSpace(title)
	runes := []rune(title)
	if len(runes) > 64 {
		title = string(runes[:64])
	}
	return title
}

// defaultPackTitle is used when the caller gave no pack name and has no
// default pack yet.
func defaultPackTitle(firstName string, packIndex int) string {
	name := strings.TrimSpace(firstName)
	if name == "" {
		name = "User"
	}
	nameRunes := []rune(name)
	if len(nameRunes) > 20 {
		nameRunes = nameRunes[:20]
	}
	suffix := fmt.Sprintf(" Pack's v%d by PyMouse", packIndex)
	maxNameRunes := 64 - len([]rune(suffix))
	if len(nameRunes) > maxNameRunes {
		nameRunes = nameRunes[:maxNameRunes]
	}
	return normalizePackTitle(string(nameRunes) + suffix)
}

// buildPackID derives a deterministic, Telegram-legal sticker set short name
// from the owner, the pack title and the bot's username: 1-64 chars, only
// English letters/digits/underscores, must start with a letter and end in
// "_by_<bot_username>". Deterministic so re-running /steal with the same
// title always targets the same set.
func buildPackID(userID int64, title, botUsername string) string {
	userHash := sha1.Sum([]byte(strconv.FormatInt(userID, 10)))
	titleHash := sha1.Sum([]byte(strings.ToLower(title)))
	username := strings.TrimSpace(botUsername)
	if username == "" {
		username = "bot"
	}
	return fmt.Sprintf("s%s%s_by_%s", hex.EncodeToString(titleHash[:])[:10], hex.EncodeToString(userHash[:])[:10], username)
}

// looksLikeEmoji reports whether s is made up only of emoji-range runes, so
// "/steal MyPack 😄" (title + emoji) can be told apart from a title whose
// last word simply isn't ASCII (e.g. a non-English pack name).
func looksLikeEmoji(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 0x1F000 && r <= 0x1FAFF: // pictographs, flags, symbols
		case r >= 0x2600 && r <= 0x27BF: // misc symbols + dingbats
		case r >= 0x2B00 && r <= 0x2BFF: // misc symbols and arrows
		case r == 0x200D, r == 0xFE0F: // ZWJ, variation selector
		case r >= 0x1F3FB && r <= 0x1F3FF: // skin tone modifiers
		default:
			return false
		}
	}
	return true
}

// parseStealArgs splits "[pack name] [emoji]" command args: when the last
// whitespace-separated token is itself an emoji, it's taken out and the rest
// becomes the pack title; otherwise the whole string is the title.
func parseStealArgs(raw string) (title, emoji string) {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return "", ""
	}
	if last := fields[len(fields)-1]; looksLikeEmoji(last) {
		emoji = last
		fields = fields[:len(fields)-1]
	}
	return normalizePackTitle(strings.Join(fields, " ")), emoji
}

// replyMedia is the source media for /steal: either an existing sticker
// (format already known, copied by file ID) or a photo ("photo": needs
// downloading and converting to a static sticker).
type replyMedia struct {
	fileID string
	format string // "static", "animated", "video", or "photo"
	emoji  string
}

// extractReplyMedia reads the stealable media off a replied-to message.
func extractReplyMedia(reply *telego.Message) (replyMedia, bool) {
	if reply == nil {
		return replyMedia{}, false
	}
	if s := reply.Sticker; s != nil {
		format := "static"
		switch {
		case s.IsAnimated:
			format = "animated"
		case s.IsVideo:
			format = "video"
		}
		return replyMedia{fileID: s.FileID, format: format, emoji: s.Emoji}, true
	}
	if len(reply.Photo) > 0 {
		return replyMedia{fileID: reply.Photo[len(reply.Photo)-1].FileID, format: "photo"}, true
	}
	if reply.Video != nil {
		return replyMedia{fileID: reply.Video.FileID, format: "video"}, true
	}
	if reply.Animation != nil {
		return replyMedia{fileID: reply.Animation.FileID, format: "video"}, true
	}
	return replyMedia{}, false
}

// stickerSuffix returns the file extension for a sticker's native format,
// and whether /getsticker supports sending it (animated .tgs stickers are
// skipped: a gzipped Lottie JSON isn't useful as a plain downloaded file).
func stickerSuffix(s *telego.Sticker) (string, bool) {
	switch {
	case s.IsAnimated:
		return "", false
	case s.IsVideo:
		return ".webm", true
	default:
		return ".webp", true
	}
}

// downloadTelegramFile downloads a bot API file by ID into dir, returning its
// local path. Mirrors the pattern in helpers/scrobblecard/avatar.go.
func downloadTelegramFile(ctx context.Context, bot *telego.Bot, fileID, dir, filename string) (string, error) {
	file, err := bot.GetFile(ctx, &telego.GetFileParams{FileID: fileID})
	if err != nil || file == nil || file.FilePath == "" {
		// Local Bot API servers may not have the file cached even when the
		// official API can resolve and serve it. Retry there before failing.
		cloud := officialBotFor(bot)
		if cloud == bot {
			return "", errors.New("could not resolve the file")
		}
		file, err = cloud.GetFile(ctx, &telego.GetFileParams{FileID: fileID})
		if err != nil || file == nil || file.FilePath == "" {
			return "", errors.New("could not resolve the file")
		}
		bot = cloud
	}

	// A local Bot API server returns the file's absolute path on disk instead
	// of a path that can be fetched with FileDownloadURL.
	if filepath.IsAbs(file.FilePath) {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return "", err
		}
		path := filepath.Join(dir, filename)
		if err := copyFile(path, file.FilePath); err != nil {
			return "", errors.New("could not save the file")
		}
		return path, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bot.FileDownloadURL(file.FilePath), nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return downloadWithOfficialBot(ctx, bot, fileID, dir, filename)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return downloadWithOfficialBot(ctx, bot, fileID, dir, filename)
	}

	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, filename)
	out, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer out.Close()
	if _, err := out.ReadFrom(resp.Body); err != nil {
		os.Remove(path)
		return "", errors.New("could not save the file")
	}
	return path, nil
}

func officialBotFor(bot *telego.Bot) *telego.Bot {
	const cloudAPIURL = "https://api.telegram.org"
	if bot == nil || strings.HasPrefix(bot.FileDownloadURL(""), cloudAPIURL+"/") {
		return bot
	}
	cloud, err := telego.NewBot(bot.Token(), telego.WithAPIServer(cloudAPIURL), telego.WithDiscardLogger())
	if err != nil {
		return bot
	}
	return cloud
}

func downloadWithOfficialBot(ctx context.Context, bot *telego.Bot, fileID, dir, filename string) (string, error) {
	cloud := officialBotFor(bot)
	if cloud == bot {
		return "", errors.New("could not download the file")
	}
	file, err := cloud.GetFile(ctx, &telego.GetFileParams{FileID: fileID})
	if err != nil || file == nil || file.FilePath == "" || filepath.IsAbs(file.FilePath) {
		return "", errors.New("could not download the file")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cloud.FileDownloadURL(file.FilePath), nil)
	if err != nil {
		return "", errors.New("could not download the file")
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return "", errors.New("could not download the file")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("could not download the file")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, filename)
	out, err := os.Create(path)
	if err != nil {
		return "", err
	}
	if _, err := out.ReadFrom(resp.Body); err != nil {
		out.Close()
		os.Remove(path)
		return "", errors.New("could not save the file")
	}
	if err := out.Close(); err != nil {
		os.Remove(path)
		return "", errors.New("could not save the file")
	}
	return path, nil
}

func copyFile(dst, src string) error {
	input, err := os.Open(src)
	if err != nil {
		return err
	}
	defer input.Close()

	output, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := output.ReadFrom(input); err != nil {
		output.Close()
		os.Remove(dst)
		return err
	}
	return output.Close()
}

// preparePhotoSticker downloads a photo and converts it into a static
// sticker PNG (longest side resized to Telegram's 512px limit).
func preparePhotoSticker(ctx context.Context, bot *telego.Bot, fileID string) (string, error) {
	path, err := downloadTelegramFile(ctx, bot, fileID, downloadDir(), uuid.NewString()+".src")
	if err != nil {
		return "", err
	}
	defer os.Remove(path)

	src, err := imaging.Open(path)
	if err != nil {
		return "", errors.New("could not read this image")
	}
	fitted := imaging.Fit(src, maxStickerSide, maxStickerSide, imaging.Lanczos)

	outPath := fmt.Sprintf("%s/%s.png", downloadDir(), uuid.NewString())
	if err := imaging.Save(fitted, outPath); err != nil {
		return "", errors.New("could not prepare the sticker image")
	}
	return outPath, nil
}

func prepareVideoSticker(ctx context.Context, bot *telego.Bot, fileID string) (string, error) {
	src, err := downloadTelegramFile(ctx, bot, fileID, downloadDir(), uuid.NewString()+".src")
	if err != nil {
		return "", err
	}
	defer os.Remove(src)
	probe := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "json", src)
	output, err := probe.Output()
	if err != nil {
		return "", errors.New("could not inspect this video")
	}
	var info struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(output, &info); err != nil {
		return "", errors.New("could not inspect this video")
	}
	duration, err := strconv.ParseFloat(info.Format.Duration, 64)
	if err != nil || duration <= 0 || duration > 3.5 {
		return "", errors.New("video or GIF must be 3.5 seconds or shorter")
	}
	dst := filepath.Join(downloadDir(), uuid.NewString()+".webm")
	filter := "scale=512:512:force_original_aspect_ratio=decrease,pad=512:512:(ow-iw)/2:(oh-ih)/2:color=0x00000000,fps=30,format=yuva420p"
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-y", "-i", src, "-t", "3.5", "-an", "-vf", filter,
		"-c:v", "libvpx-vp9", "-b:v", "0", "-crf", "32",
		"-deadline", "good", "-cpu-used", "2", dst,
	)
	if _, err := cmd.CombinedOutput(); err != nil {
		os.Remove(dst)
		return "", errors.New("could not convert this video or GIF into a sticker")
	}
	return dst, nil
}

// buildInputSticker prepares a telego.InputSticker for media and a cleanup
// func for any temporary file it created. An existing sticker is referenced
// by file ID directly (Telegram already has it in the right format), so this
// only touches disk for photos.
func buildInputSticker(ctx context.Context, bot *telego.Bot, media replyMedia, emoji string) (telego.InputSticker, func(), error) {
	noop := func() {}
	if media.format == "video" {
		path, err := prepareVideoSticker(ctx, bot, media.fileID)
		if err != nil {
			return telego.InputSticker{}, noop, err
		}
		file, err := os.Open(path)
		if err != nil {
			os.Remove(path)
			return telego.InputSticker{}, noop, errors.New("could not read the prepared sticker")
		}
		input := telego.InputSticker{
			Sticker:   telegoutil.File(file),
			Format:    "video",
			EmojiList: []string{emoji},
		}
		cleanup := func() {
			file.Close()
			os.Remove(path)
		}
		return input, cleanup, nil
	}
	if media.format != "photo" {
		return telego.InputSticker{
			Sticker:   telego.InputFile{FileID: media.fileID},
			Format:    media.format,
			EmojiList: []string{emoji},
		}, noop, nil
	}

	path, err := preparePhotoSticker(ctx, bot, media.fileID)
	if err != nil {
		return telego.InputSticker{}, noop, err
	}
	file, err := os.Open(path)
	if err != nil {
		os.Remove(path)
		return telego.InputSticker{}, noop, errors.New("could not read the prepared sticker")
	}
	cleanup := func() {
		file.Close()
		os.Remove(path)
	}
	return telego.InputSticker{
		Sticker:   telegoutil.File(file),
		Format:    "static",
		EmojiList: []string{emoji},
	}, cleanup, nil
}

// addOrCreatePack adds sticker to the user's pack, creating it first if it
// doesn't exist yet. Returns true when a brand new pack was created.
func addOrCreatePack(ctx context.Context, bot *telego.Bot, userID int64, packID, title string, sticker telego.InputSticker) (bool, error) {
	err := bot.AddStickerToSet(ctx, &telego.AddStickerToSetParams{
		UserID:  userID,
		Name:    packID,
		Sticker: sticker,
	})
	if err == nil {
		return false, nil
	}
	if !isUnknownPackError(err) {
		return false, err
	}
	if file := sticker.Sticker.File; file != nil {
		seeker, ok := file.(interface {
			Seek(int64, int) (int64, error)
		})
		if !ok {
			return false, errors.New("could not reuse sticker file")
		}
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			return false, fmt.Errorf("could not rewind sticker file: %w", err)
		}
	}
	err = bot.CreateNewStickerSet(ctx, &telego.CreateNewStickerSetParams{
		UserID:      userID,
		Name:        packID,
		Title:       title,
		Stickers:    []telego.InputSticker{sticker},
		StickerType: telego.StickerTypeRegular,
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

// retryAfterFloodControl runs op, sleeping and retrying whenever Telegram
// reports flood control with a retry_after (used by /stealpack's loop).
func retryAfterFloodControl(ctx context.Context, op func() error) error {
	for {
		err := op()
		if err == nil {
			return nil
		}
		var apiErr *telegoapi.Error
		if !errors.As(err, &apiErr) || apiErr.Parameters == nil || apiErr.Parameters.RetryAfter <= 0 {
			return err
		}
		select {
		case <-time.After(time.Duration(apiErr.Parameters.RetryAfter) * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func apiErrorDescription(err error) (string, bool) {
	var apiErr *telegoapi.Error
	if !errors.As(err, &apiErr) {
		return "", false
	}
	return strings.ToLower(apiErr.Description), true
}

func isUnknownPackError(err error) bool {
	d, ok := apiErrorDescription(err)
	return ok && (strings.Contains(d, "stickerset_invalid") || strings.Contains(d, "sticker set not found"))
}

func isPackFullError(err error) bool {
	d, ok := apiErrorDescription(err)
	return ok && (strings.Contains(d, "stickers_too_much") || strings.Contains(d, "sticker set is full"))
}

// mapStickerError turns a Telegram Bot API error from a sticker-set write
// into a short, translated, user-facing reason, falling back to the
// server's own description when it doesn't match a known case.
func mapStickerError(l func(string) string, err error) string {
	d, ok := apiErrorDescription(err)
	if !ok {
		return err.Error()
	}
	switch {
	case strings.Contains(d, "sticker_emoji_invalid") || strings.Contains(d, "invalid sticker emoji"):
		return l("stickers.errors.invalid-emoji")
	case strings.Contains(d, "stickerset_invalid"):
		return l("stickers.errors.pack-not-found")
	case strings.Contains(d, "stickers_too_much"):
		return l("stickers.errors.pack-full")
	case strings.Contains(d, "peer_id_invalid"):
		return l("stickers.errors.start-bot-first")
	default:
		return d
	}
}

// validUserPacks returns the user's tracked packs after pruning any Telegram
// no longer recognizes (e.g. deleted via @Stickers outside the bot), and
// makes sure exactly one is marked default whenever at least one remains.
func validUserPacks(ctx context.Context, bot *telego.Bot, userID int64) []models.StickerPack {
	packs := repositories.GetStickerPacks(userID)
	alive := make([]models.StickerPack, 0, len(packs))
	for _, p := range packs {
		if _, err := bot.GetStickerSet(ctx, &telego.GetStickerSetParams{Name: p.PackID}); err != nil && isUnknownPackError(err) {
			repositories.RemoveStickerPack(userID, p.PackID)
			continue
		}
		alive = append(alive, p)
	}
	if len(alive) > 0 && !anyDefault(alive) {
		repositories.SetDefaultStickerPack(userID, alive[0].PackID)
		alive[0].IsDefault = true
	}
	return alive
}

func anyDefault(packs []models.StickerPack) bool {
	for _, p := range packs {
		if p.IsDefault {
			return true
		}
	}
	return false
}

// resolvePackTarget finds a tracked pack by 1-based index or by title
// (case-insensitive), as typed after /switch or /delpack.
func resolvePackTarget(packs []models.StickerPack, raw string) *models.StickerPack {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if n, err := strconv.Atoi(raw); err == nil {
		if n >= 1 && n <= len(packs) {
			return &packs[n-1]
		}
		return nil
	}
	for i := range packs {
		if strings.EqualFold(packs[i].Title, raw) {
			return &packs[i]
		}
	}
	return nil
}
