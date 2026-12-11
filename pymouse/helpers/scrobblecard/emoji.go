package scrobblecard

// Emoji support.
//
// Apple Color Emoji (and most modern color emoji fonts) store glyphs as PNG
// bitmaps in the CBDT/CBLC tables, not as outlines. golang.org/x/image can
// parse the font and map runes to glyph ids, but it refuses to load colored
// glyphs ("sfnt: colored glyph"), so a card that mixes "🎵 song" would drop
// the emoji. The small renderer below reads just the CBLC index and the PNGs
// it needs from CBDT, which keeps the font on disk instead of loading it into
// memory.
//
// Only the parts needed to lay text out horizontally are implemented:
// cmap format 12 (rune -> glyph), index format 1, image formats 17/18.

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"math"
	"os"
	"strings"
	"sync"

	"github.com/disintegration/imaging"
	"github.com/fogleman/gg"
	"golang.org/x/image/font"
)

type emojiSubtable struct {
	first, last     uint16
	imageFormat     uint16
	imageDataOffset uint32
	offsets         []uint32 // index format 1: last-first+2 entries
}

type emojiStrike struct {
	ppem    int
	subtabs []emojiSubtable
}

type emojiFont struct {
	file    *os.File
	cbdt    uint32
	cmap    []byte // format 12 subtable, starting at "format"
	strikes []emojiStrike

	mu      sync.Mutex
	bitmaps map[emojiCacheKey]image.Image
	metrics map[emojiCacheKey]emojiBitmap
}

type emojiCacheKey struct {
	gid  uint16
	ppem int
}

type emojiBitmap struct {
	img                     image.Image
	width, height           int
	bearingX, bearingY, adv int
	ppem                    int
}

var (
	emojiMu    sync.Mutex
	emojiFonts = map[string]*emojiFont{}
)

// emojiFor returns the shared color emoji font for path, or nil when the font
// is missing/unreadable (callers then fall back to the text face).
func emojiFor(path string) *emojiFont {
	if path == "" {
		return nil
	}
	emojiMu.Lock()
	defer emojiMu.Unlock()
	if ef, ok := emojiFonts[path]; ok {
		return ef
	}
	ef := openEmojiFont(path)
	emojiFonts[path] = ef
	return ef
}

func openEmojiFont(path string) *emojiFont {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	hdr := make([]byte, 12)
	if _, err := f.ReadAt(hdr, 0); err != nil {
		f.Close()
		return nil
	}
	numTables := int(binary.BigEndian.Uint16(hdr[4:6]))
	dir := make([]byte, numTables*16)
	if _, err := f.ReadAt(dir, 12); err != nil {
		f.Close()
		return nil
	}
	table := func(tag string) (off, length uint32, ok bool) {
		for i := 0; i < numTables; i++ {
			rec := dir[i*16:]
			if string(rec[0:4]) != tag {
				continue
			}
			return binary.BigEndian.Uint32(rec[8:12]), binary.BigEndian.Uint32(rec[12:16]), true
		}
		return 0, 0, false
	}

	cbdtOff, _, ok := table("CBDT")
	if !ok {
		f.Close()
		return nil
	}
	cblcOff, cblcLen, ok := table("CBLC")
	if !ok {
		f.Close()
		return nil
	}
	cblc := make([]byte, cblcLen)
	if _, err := f.ReadAt(cblc, int64(cblcOff)); err != nil {
		f.Close()
		return nil
	}
	cmapOff, cmapLen, ok := table("cmap")
	if !ok {
		f.Close()
		return nil
	}
	rawCmap := make([]byte, cmapLen)
	if _, err := f.ReadAt(rawCmap, int64(cmapOff)); err != nil {
		f.Close()
		return nil
	}
	cmap := findCmapFormat12(rawCmap)
	if cmap == nil {
		f.Close()
		return nil
	}

	ef := &emojiFont{
		file:    f,
		cbdt:    cbdtOff,
		cmap:    cmap,
		bitmaps: make(map[emojiCacheKey]image.Image),
		metrics: make(map[emojiCacheKey]emojiBitmap),
	}
	if !ef.parseStrikes(cblc) {
		f.Close()
		return nil
	}
	return ef
}

// findCmapFormat12 returns the format 12 subtable (preferring full Unicode),
// or nil when the font has none.
func findCmapFormat12(cmap []byte) []byte {
	if len(cmap) < 4 {
		return nil
	}
	n := int(binary.BigEndian.Uint16(cmap[2:4]))
	var fallback []byte
	for i := 0; i < n; i++ {
		rec := 4 + i*8
		if rec+8 > len(cmap) {
			break
		}
		platform := binary.BigEndian.Uint16(cmap[rec : rec+2])
		encoding := binary.BigEndian.Uint16(cmap[rec+2 : rec+4])
		off := int(binary.BigEndian.Uint32(cmap[rec+4 : rec+8]))
		if off+2 > len(cmap) || binary.BigEndian.Uint16(cmap[off:off+2]) != 12 {
			continue
		}
		sub := cmap[off:]
		if platform == 0 || (platform == 3 && encoding == 10) {
			return sub
		}
		if fallback == nil {
			fallback = sub
		}
	}
	return fallback
}

func (ef *emojiFont) parseStrikes(cblc []byte) bool {
	if len(cblc) < 8 {
		return false
	}
	numSizes := int(binary.BigEndian.Uint32(cblc[4:8]))
	for i := 0; i < numSizes; i++ {
		o := 8 + i*48
		if o+48 > len(cblc) {
			return false
		}
		arrayOff := int(binary.BigEndian.Uint32(cblc[o : o+4]))
		numSub := int(binary.BigEndian.Uint32(cblc[o+8 : o+12]))
		ppem := int(cblc[o+44])
		base := arrayOff
		strike := emojiStrike{ppem: ppem}
		for k := 0; k < numSub; k++ {
			e := base + k*8
			if e+8 > len(cblc) {
				return false
			}
			first := binary.BigEndian.Uint16(cblc[e : e+2])
			last := binary.BigEndian.Uint16(cblc[e+2 : e+4])
			add := int(binary.BigEndian.Uint32(cblc[e+4 : e+8]))
			subBase := base + add
			if subBase+8 > len(cblc) || last < first {
				continue
			}
			indexFormat := binary.BigEndian.Uint16(cblc[subBase : subBase+2])
			imageFormat := binary.BigEndian.Uint16(cblc[subBase+2 : subBase+4])
			imageDataOffset := binary.BigEndian.Uint32(cblc[subBase+4 : subBase+8])
			if indexFormat != 1 {
				continue // Apple Color Emoji only uses index format 1
			}
			count := int(last-first) + 2
			offBase := subBase + 8
			if offBase+count*4 > len(cblc) {
				continue
			}
			offsets := make([]uint32, count)
			for j := 0; j < count; j++ {
				offsets[j] = binary.BigEndian.Uint32(cblc[offBase+j*4 : offBase+j*4+4])
			}
			strike.subtabs = append(strike.subtabs, emojiSubtable{
				first:           first,
				last:            last,
				imageFormat:     imageFormat,
				imageDataOffset: imageDataOffset,
				offsets:         offsets,
			})
		}
		if len(strike.subtabs) > 0 {
			ef.strikes = append(ef.strikes, strike)
		}
	}
	return len(ef.strikes) > 0
}

func (ef *emojiFont) glyphID(r rune) uint16 {
	if len(ef.cmap) < 16 {
		return 0
	}
	nGroups := int(binary.BigEndian.Uint32(ef.cmap[12:16]))
	groups := ef.cmap[16:]
	lo, hi := 0, nGroups-1
	for lo <= hi {
		mid := (lo + hi) / 2
		g := mid * 12
		if g+12 > len(groups) {
			return 0
		}
		start := binary.BigEndian.Uint32(groups[g : g+4])
		end := binary.BigEndian.Uint32(groups[g+4 : g+8])
		startGID := binary.BigEndian.Uint32(groups[g+8 : g+12])
		ru := uint32(r)
		switch {
		case ru < start:
			hi = mid - 1
		case ru > end:
			lo = mid + 1
		default:
			gid := startGID + ru - start
			if gid > 0xFFFF {
				return 0
			}
			return uint16(gid)
		}
	}
	return 0
}

func (ef *emojiFont) strikeFor(ppem float64) *emojiStrike {
	best := &ef.strikes[0]
	bestDiff := math.Abs(float64(best.ppem) - ppem)
	for i := 1; i < len(ef.strikes); i++ {
		d := math.Abs(float64(ef.strikes[i].ppem) - ppem)
		if d < bestDiff {
			best, bestDiff = &ef.strikes[i], d
		}
	}
	return best
}

func (ef *emojiFont) subtableFor(strike *emojiStrike, gid uint16) *emojiSubtable {
	for i := range strike.subtabs {
		sub := &strike.subtabs[i]
		if gid >= sub.first && gid <= sub.last {
			return sub
		}
	}
	return nil
}

// glyphData reads the raw image record for gid and returns its metrics plus
// the PNG payload.
func (ef *emojiFont) glyphData(gid uint16, ppem float64) (emojiBitmap, []byte, bool) {
	var out emojiBitmap
	strike := ef.strikeFor(ppem)
	sub := ef.subtableFor(strike, gid)
	if sub == nil {
		return out, nil, false
	}
	idx := int(gid - sub.first)
	if idx+1 >= len(sub.offsets) {
		return out, nil, false
	}
	start := sub.imageDataOffset + sub.offsets[idx]
	end := sub.imageDataOffset + sub.offsets[idx+1]
	if end <= start {
		return out, nil, false
	}
	buf := make([]byte, end-start)
	if _, err := ef.file.ReadAt(buf, int64(ef.cbdt+start)); err != nil {
		return out, nil, false
	}
	out.ppem = strike.ppem
	switch sub.imageFormat {
	case 17:
		if len(buf) < 9 {
			return out, nil, false
		}
		out.height = int(buf[0])
		out.width = int(buf[1])
		out.bearingX = int(int8(buf[2]))
		out.bearingY = int(int8(buf[3]))
		out.adv = int(buf[4])
		n := int(binary.BigEndian.Uint32(buf[5:9]))
		if 9+n > len(buf) {
			return out, nil, false
		}
		return out, buf[9 : 9+n], true
	case 18:
		if len(buf) < 12 {
			return out, nil, false
		}
		out.height = int(buf[0])
		out.width = int(buf[1])
		out.bearingX = int(int8(buf[2]))
		out.bearingY = int(int8(buf[3]))
		out.adv = int(buf[4])
		n := int(binary.BigEndian.Uint32(buf[8:12]))
		if 12+n > len(buf) {
			return out, nil, false
		}
		return out, buf[12 : 12+n], true
	}
	return out, nil, false
}

func (ef *emojiFont) metricFor(gid uint16, ppem float64) (emojiBitmap, bool) {
	strike := ef.strikeFor(ppem)
	key := emojiCacheKey{gid: gid, ppem: strike.ppem}
	ef.mu.Lock()
	met, ok := ef.metrics[key]
	ef.mu.Unlock()
	if ok {
		return met, met.adv > 0
	}
	met, _, ok = ef.glyphData(gid, ppem)
	if !ok {
		return met, false
	}
	ef.mu.Lock()
	ef.metrics[key] = met
	ef.mu.Unlock()
	return met, true
}

func (ef *emojiFont) bitmap(gid uint16, ppem float64) (emojiBitmap, bool) {
	strike := ef.strikeFor(ppem)
	key := emojiCacheKey{gid: gid, ppem: strike.ppem}
	ef.mu.Lock()
	img, ok := ef.bitmaps[key]
	ef.mu.Unlock()
	if ok {
		met, _ := ef.metricFor(gid, ppem)
		met.img = img
		return met, true
	}
	met, data, ok := ef.glyphData(gid, ppem)
	if !ok {
		return met, false
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return met, false
	}
	if len(ef.bitmaps) > 512 { // simple bound; cards are short-lived
		ef.mu.Lock()
		ef.bitmaps = make(map[emojiCacheKey]image.Image)
		ef.mu.Unlock()
	}
	ef.mu.Lock()
	ef.bitmaps[key] = decoded
	ef.metrics[key] = met
	ef.mu.Unlock()
	met.img = decoded
	return met, true
}

// isEmojiRune reports whether r is best rendered by the color emoji font.
// It intentionally excludes plain ASCII/Latin so ordinary text keeps using the
// card face.
func isEmojiRune(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF: // pictographs, flags, symbols
		return true
	case r >= 0x2600 && r <= 0x27BF: // misc symbols + dingbats
		return true
	case r >= 0x2B00 && r <= 0x2BFF: // misc symbols and arrows
		return true
	case r == 0x200D, r == 0x20E3, r == 0xFE0F: // ZWJ, keycap, VS16
		return true
	case r >= 0x1F3FB && r <= 0x1F3FF: // skin tone modifiers
		return true
	}
	return false
}

func isEmojiModifier(r rune) bool {
	return r == 0x200D || r == 0x20E3 || r == 0xFE0F || (r >= 0x1F3FB && r <= 0x1F3FF)
}

func hasEmoji(s string) bool {
	for _, r := range s {
		if isEmojiRune(r) && !isEmojiModifier(r) {
			return true
		}
	}
	return false
}

// measureRich measures text using face for ordinary runs and the emoji font
// for emoji runs. size is the pixel size of face.
func measureRich(text string, face font.Face, ef *emojiFont, size float64) float64 {
	if ef == nil || !hasEmoji(text) {
		return float64(font.MeasureString(face, text)) / 64
	}
	var width float64
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			width += float64(font.MeasureString(face, run.String())) / 64
			run.Reset()
		}
	}
	for _, r := range text {
		if !isEmojiRune(r) {
			run.WriteRune(r)
			continue
		}
		flush()
		if isEmojiModifier(r) {
			continue
		}
		gid := ef.glyphID(r)
		if gid == 0 {
			width += size * 0.9
			continue
		}
		met, ok := ef.metricFor(gid, size)
		if !ok || met.adv <= 0 {
			width += size * 0.9
			continue
		}
		width += float64(met.adv) * size / float64(met.ppem)
	}
	flush()
	return width
}

// drawRich draws text at (x, baseline), replacing emoji runs with the color
// bitmap glyphs. It returns the advance width.
func drawRich(dc *gg.Context, text string, face font.Face, ef *emojiFont, size, x, baseline float64) float64 {
	if ef == nil || !hasEmoji(text) {
		dc.SetFontFace(face)
		dc.DrawString(text, x, baseline)
		return float64(font.MeasureString(face, text)) / 64
	}
	cur := x
	var run strings.Builder
	flush := func() {
		if run.Len() == 0 {
			return
		}
		s := run.String()
		dc.SetFontFace(face)
		dc.DrawString(s, cur, baseline)
		cur += float64(font.MeasureString(face, s)) / 64
		run.Reset()
	}
	for _, r := range text {
		if !isEmojiRune(r) {
			run.WriteRune(r)
			continue
		}
		flush()
		if isEmojiModifier(r) {
			continue
		}
		gid := ef.glyphID(r)
		if gid == 0 {
			run.WriteRune(r)
			continue
		}
		met, ok := ef.bitmap(gid, size)
		if !ok || met.width <= 0 || met.height <= 0 {
			run.WriteRune(r)
			continue
		}
		scale := size / float64(met.ppem)
		w := int(math.Round(float64(met.width) * scale))
		h := int(math.Round(float64(met.height) * scale))
		if w < 1 {
			w = 1
		}
		if h < 1 {
			h = 1
		}
		img := imaging.Resize(met.img, w, h, imaging.Lanczos)
		dx := cur + float64(met.bearingX)*scale
		dy := baseline - float64(met.bearingY)*scale
		dc.DrawImage(img, int(math.Round(dx)), int(math.Round(dy)))
		cur += float64(met.adv) * scale
	}
	flush()
	return cur - x
}

// drawRichAnchored draws text with ax=0 (left) .. ax=1 (right) anchoring,
// truncating to maxW when maxW > 0.
func drawRichAnchored(dc *gg.Context, text string, face font.Face, ef *emojiFont, size, x, baseline, ax, maxW float64) {
	if maxW > 0 {
		text = truncateRich(text, face, ef, size, maxW)
	}
	w := measureRich(text, face, ef, size)
	drawRich(dc, text, face, ef, size, x-ax*w, baseline)
}

// truncateRich truncates text to max while measuring emoji as their real
// bitmap advance widths.
func truncateRich(text string, face font.Face, ef *emojiFont, size, max float64) string {
	if measureRich(text, face, ef, size) <= max {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 {
		runes = runes[:len(runes)-1]
		s := string(runes) + "..."
		if measureRich(s, face, ef, size) <= max {
			return s
		}
	}
	return ""
}
