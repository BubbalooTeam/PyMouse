package weather

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"math"
	"pymouse/pymouse/assets"
	"sort"
	"sync"

	"github.com/disintegration/imaging"
)

// The weather card draws its icons with the same emoji font as the /emoji
// command: AppleColorEmoji-Linux.ttf. It is required; there is no fallback to
// the PNG icons. The font is a bitmap font (CBDT/CBLC) which the Go font
// libraries cannot rasterise, so the PNG of each glyph is read straight from
// the tables.
//
// If the file lives somewhere else in your assets, add the path here.
var emojiFontPaths = []string{
	"pymouse/assets/fonts/emoji/AppleColorEmoji-Linux.ttf",
	"pymouse/assets/fonts/AppleColorEmoji-Linux.ttf",
	"pymouse/assets/emoji/AppleColorEmoji-Linux.ttf",
	"pymouse/assets/emojis/AppleColorEmoji-Linux.ttf",
	"pymouse/assets/AppleColorEmoji-Linux.ttf",
}

// weatherEmoji maps the weather.com icon codes (0-47) to emoji.
var weatherEmoji = map[int]rune{
	0: 0x1F32A, 1: 0x1F300, 2: 0x1F300, 3: 0x26C8, 4: 0x26C8,
	5: 0x1F328, 6: 0x1F328, 7: 0x1F328, 8: 0x1F327, 9: 0x1F327,
	10: 0x1F327, 11: 0x1F326, 12: 0x1F327, 13: 0x1F328, 14: 0x1F328,
	15: 0x1F328, 16: 0x2744, 17: 0x26C8, 18: 0x1F327, 19: 0x1F32B,
	20: 0x1F32B, 21: 0x1F32B, 22: 0x1F32B, 23: 0x1F4A8, 24: 0x1F4A8,
	25: 0x2744, 26: 0x2601, 27: 0x2601, 28: 0x1F325, 29: 0x2601,
	30: 0x26C5, 31: 0x1F319, 32: 0x2600, 33: 0x1F319, 34: 0x1F324,
	35: 0x1F327, 36: 0x1F321, 37: 0x1F329, 38: 0x26C8, 39: 0x1F326,
	40: 0x1F327, 41: 0x1F328, 42: 0x2744, 43: 0x2744, 44: 0x2753,
	45: 0x1F327, 46: 0x1F328, 47: 0x26C8,
}

func emojiForIcon(code int) rune {
	if r, ok := weatherEmoji[code]; ok {
		return r
	}
	return 0x2753
}

type emojiFont struct {
	cblc, cbdt []byte
	lookup     func(rune) (uint16, bool)
	glyphs     sync.Map // rune -> image.Image (native size)
	sized      sync.Map // emojiSizeKey -> image.Image
}

type emojiSizeKey struct {
	r    rune
	size int
}

var (
	emojiOnce sync.Once
	emojiInst *emojiFont
	emojiErr  error
)

func loadEmojiFont() (*emojiFont, error) {
	emojiOnce.Do(func() {
		var data []byte
		var lastErr error
		for _, p := range emojiFontPaths {
			b, err := assets.ReadFile(p)
			if err == nil && len(b) > 0 {
				data, lastErr = b, nil
				break
			}
			lastErr = err
		}
		if data == nil {
			emojiErr = fmt.Errorf("weather card: emoji font AppleColorEmoji-Linux.ttf not found (tried %v): %v", emojiFontPaths, lastErr)
			return
		}
		emojiInst, emojiErr = parseEmojiFont(data)
	})
	return emojiInst, emojiErr
}

func parseEmojiFont(data []byte) (*emojiFont, error) {
	if len(data) < 12 {
		return nil, fmt.Errorf("emoji font: file too small")
	}
	n := int(binary.BigEndian.Uint16(data[4:]))
	tables := map[string][]byte{}
	for i := 0; i < n; i++ {
		rec := 12 + i*16
		if rec+16 > len(data) {
			break
		}
		tag := string(data[rec : rec+4])
		off := int(binary.BigEndian.Uint32(data[rec+8:]))
		ln := int(binary.BigEndian.Uint32(data[rec+12:]))
		if off < 0 || off+ln > len(data) {
			continue
		}
		tables[tag] = data[off : off+ln]
	}
	for _, t := range []string{"CBDT", "CBLC", "cmap"} {
		if tables[t] == nil {
			return nil, fmt.Errorf("emoji font: missing %s table (a CBDT bitmap emoji font is required)", t)
		}
	}
	lookup, err := parseCmap(tables["cmap"])
	if err != nil {
		return nil, err
	}
	return &emojiFont{cblc: tables["CBLC"], cbdt: tables["CBDT"], lookup: lookup}, nil
}

func parseCmap(t []byte) (func(rune) (uint16, bool), error) {
	if len(t) < 4 {
		return nil, fmt.Errorf("emoji font: bad cmap")
	}
	n := int(binary.BigEndian.Uint16(t[2:]))
	var f12, f4 []byte
	for i := 0; i < n; i++ {
		rec := 4 + i*8
		if rec+8 > len(t) {
			break
		}
		off := int(binary.BigEndian.Uint32(t[rec+4:]))
		if off+2 > len(t) {
			continue
		}
		switch binary.BigEndian.Uint16(t[off:]) {
		case 12:
			if f12 == nil {
				f12 = t[off:]
			}
		case 4:
			if f4 == nil {
				f4 = t[off:]
			}
		}
	}
	if f12 == nil && f4 == nil {
		return nil, fmt.Errorf("emoji font: no usable cmap subtable")
	}
	return func(r rune) (uint16, bool) {
		if f12 != nil {
			ng := int(binary.BigEndian.Uint32(f12[12:]))
			for g := 0; g < ng; g++ {
				p := 16 + g*12
				if p+12 > len(f12) {
					break
				}
				start := rune(binary.BigEndian.Uint32(f12[p:]))
				end := rune(binary.BigEndian.Uint32(f12[p+4:]))
				if r >= start && r <= end {
					return uint16(binary.BigEndian.Uint32(f12[p+8:]) + uint32(r-start)), true
				}
			}
		}
		if f4 != nil && r <= 0xFFFF {
			segX2 := int(binary.BigEndian.Uint16(f4[6:]))
			ends := 14
			starts := ends + segX2 + 2
			deltas := starts + segX2
			ranges := deltas + segX2
			for s := 0; s < segX2; s += 2 {
				end := rune(binary.BigEndian.Uint16(f4[ends+s:]))
				if r > end {
					continue
				}
				start := rune(binary.BigEndian.Uint16(f4[starts+s:]))
				if r < start {
					return 0, false
				}
				delta := binary.BigEndian.Uint16(f4[deltas+s:])
				ro := binary.BigEndian.Uint16(f4[ranges+s:])
				if ro == 0 {
					return uint16(uint16(r) + delta), true
				}
				p := ranges + s + int(ro) + int(r-start)*2
				if p+2 > len(f4) {
					return 0, false
				}
				g := binary.BigEndian.Uint16(f4[p:])
				if g == 0 {
					return 0, false
				}
				return g + delta, true
			}
		}
		return 0, false
	}, nil
}

// glyphPNG finds the PNG bytes of a glyph in the largest strike.
func (e *emojiFont) glyphPNG(gid uint16) ([]byte, error) {
	b := e.cblc
	if len(b) < 8 {
		return nil, fmt.Errorf("bad CBLC")
	}
	numSizes := int(binary.BigEndian.Uint32(b[4:]))
	// Visit the strikes from the largest ppem down, so the glyph is taken from
	// the highest resolution bitmap available. The strikes are stored smallest
	// first (20px in Apple Color Emoji), and taking the first match made the
	// icons blurry once scaled up to the card size.
	order := make([]int, 0, numSizes)
	for s := 0; s < numSizes; s++ {
		if 8+s*48+48 > len(b) {
			break
		}
		order = append(order, s)
	}
	sort.SliceStable(order, func(i, j int) bool {
		return b[8+order[i]*48+44] > b[8+order[j]*48+44]
	})
	for _, s := range order {
		rec := 8 + s*48
		arrOff := int(binary.BigEndian.Uint32(b[rec:]))
		numSub := int(binary.BigEndian.Uint32(b[rec+8:]))
		for i := 0; i < numSub; i++ {
			ent := arrOff + i*8
			if ent+8 > len(b) {
				break
			}
			first := binary.BigEndian.Uint16(b[ent:])
			last := binary.BigEndian.Uint16(b[ent+2:])
			if gid < first || gid > last {
				continue
			}
			sub := arrOff + int(binary.BigEndian.Uint32(b[ent+4:]))
			indexFmt := binary.BigEndian.Uint16(b[sub:])
			imgFmt := binary.BigEndian.Uint16(b[sub+2:])
			dataOff := int(binary.BigEndian.Uint32(b[sub+4:]))
			idx := int(gid - first)
			var start, end int
			switch indexFmt {
			case 1:
				start = int(binary.BigEndian.Uint32(b[sub+8+idx*4:]))
				end = int(binary.BigEndian.Uint32(b[sub+8+(idx+1)*4:]))
			case 3:
				start = int(binary.BigEndian.Uint16(b[sub+8+idx*2:]))
				end = int(binary.BigEndian.Uint16(b[sub+8+(idx+1)*2:]))
			case 2:
				size := int(binary.BigEndian.Uint32(b[sub+8:]))
				start, end = size*idx, size*(idx+1)
			default:
				return nil, fmt.Errorf("emoji font: unsupported CBLC index format %d", indexFmt)
			}
			if end <= start {
				continue
			}
			p := dataOff + start
			if p < 0 || p >= len(e.cbdt) {
				return nil, fmt.Errorf("emoji font: bad glyph offset")
			}
			d := e.cbdt[p:]
			switch imgFmt {
			case 17:
				if len(d) < 9 {
					return nil, fmt.Errorf("short CBDT glyph")
				}
				n := int(binary.BigEndian.Uint32(d[5:]))
				if 9+n > len(d) {
					return nil, fmt.Errorf("emoji font: glyph data truncated")
				}
				return d[9 : 9+n], nil
			case 18:
				if len(d) < 12 {
					return nil, fmt.Errorf("short CBDT glyph")
				}
				n := int(binary.BigEndian.Uint32(d[8:]))
				if 12+n > len(d) {
					return nil, fmt.Errorf("emoji font: glyph data truncated")
				}
				return d[12 : 12+n], nil
			case 19:
				if len(d) < 4 {
					return nil, fmt.Errorf("short CBDT glyph")
				}
				n := int(binary.BigEndian.Uint32(d[0:]))
				if 4+n > len(d) {
					return nil, fmt.Errorf("emoji font: glyph data truncated")
				}
				return d[4 : 4+n], nil
			}
			return nil, fmt.Errorf("emoji font: unsupported CBDT image format %d", imgFmt)
		}
	}
	return nil, fmt.Errorf("emoji font: glyph %d has no bitmap", gid)
}

func (e *emojiFont) native(r rune) (image.Image, error) {
	if v, ok := e.glyphs.Load(r); ok {
		return v.(image.Image), nil
	}
	gid, ok := e.lookup(r)
	if !ok || gid == 0 {
		return nil, fmt.Errorf("emoji font: U+%04X not in font", r)
	}
	raw, err := e.glyphPNG(gid)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	e.glyphs.Store(r, img)
	return img, nil
}

// emojiImage returns the emoji scaled so its width is size pixels.
func emojiImage(r rune, size int) (image.Image, error) {
	ef, err := loadEmojiFont()
	if err != nil {
		return nil, err
	}
	key := emojiSizeKey{r, size}
	if v, ok := ef.sized.Load(key); ok {
		return v.(image.Image), nil
	}
	src, err := ef.native(r)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	h := int(math.Round(float64(size) * float64(b.Dy()) / float64(b.Dx())))
	out := imaging.Resize(src, size, h, imaging.Lanczos)
	ef.sized.Store(key, out)
	return out, nil
}
