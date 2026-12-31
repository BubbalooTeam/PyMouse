package medialib

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mymmrac/telego"
)

// MediaKind identifies the kind of a downloaded media file.
type MediaKind uint8

const (
	MediaPhoto MediaKind = iota + 1
	MediaVideo
)

// MediaFile is a single file produced by a download.
type MediaFile struct {
	Path string
	Kind MediaKind
}

// Download is the result of a platform download, shared by TikTok, Instagram, ...
type Download struct {
	Directory   string
	SourceURL   string
	Description string
	Caption     string
	Files       []MediaFile
}

// ClassifyMediaKind classifies a file by extension.
func ClassifyMediaKind(path string) (MediaKind, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return MediaPhoto, true
	case ".mp4", ".m4v", ".mov", ".webm":
		return MediaVideo, true
	default:
		return 0, false
	}
}

// MakeCaption trims and clamps a description to Telegram's caption limit.
func MakeCaption(description string) string {
	description = strings.TrimSpace(description)
	if runes := []rune(description); len(runes) > 1024 {
		description = string(runes[:1023]) + "…"
	}
	return description
}

// SortPaths sorts file paths so captions attach to the first file deterministically.
func SortPaths(paths []string) {
	sort.Strings(paths)
}

// ToInputMedia converts a MediaFile into a Telegram InputMedia ready to send.
func (m MediaFile) ToInputMedia(caption string) (telego.InputMedia, error) {
	file, err := os.Open(m.Path)
	if err != nil {
		return nil, err
	}
	input := telego.InputFile{File: file}
	switch m.Kind {
	case MediaPhoto:
		return &telego.InputMediaPhoto{Type: telego.MediaTypePhoto, Media: input, Caption: caption, ParseMode: "HTML"}, nil
	case MediaVideo:
		return &telego.InputMediaVideo{Type: telego.MediaTypeVideo, Media: input, Caption: caption, ParseMode: "HTML"}, nil
	default:
		_ = file.Close()
		return nil, fmt.Errorf("unsupported media kind: %d", m.Kind)
	}
}
