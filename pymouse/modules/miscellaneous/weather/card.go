package weather

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"pymouse/pymouse/assets"
	"pymouse/pymouse/config"
	"pymouse/pymouse/helpers/utils"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/disintegration/imaging"
	"github.com/fogleman/gg"
	"github.com/google/uuid"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// The card is designed on a 600x250 canvas (see the Figma export) and rendered
// at cardScale times that size.
const (
	cardW     = 600.0
	cardFullH = 250.0
	// Height used when there is no Civil Defense banner: the banner area is
	// dropped instead of leaving an empty strip at the bottom.
	cardCompactH = 214.0
	// cardExtendedH adds room for the rain chart panel below the existing
	// hourly/weekly panels of the extended ("+") card.
	cardExtendedH = cardFullH + 58.0
	cardScale     = 4.0
)

// ---------------------------------------------------------------- fonts ----

type fontWeight int

const (
	wRegular fontWeight = iota
	wMedium
	wSemiBold
	wBold
)

const cardFontDir = "pymouse/assets/fonts/"

// The card uses Inter, the same family as the music card, and nothing else:
// if a file below is missing the card returns an error instead of silently
// using another font.
var cardFontFiles = map[fontWeight][]string{
	wRegular:  {"Inter-Regular.ttf"},
	wMedium:   {"Inter-Medium.ttf"},
	wSemiBold: {"Inter-SemiBold.ttf"},
	wBold:     {"Inter-Bold.ttf"},
}

// fontSizeScale converts the design's sizes (measured on the SF Pro mockups,
// where the cap height is 0.705 em) so text keeps the same visual size with
// Inter, whose cap height is 0.727 em.
const fontSizeScale = 1.0

type faceKey struct {
	w    fontWeight
	size int // size in px * 100
}

type cardFonts struct {
	parsed map[fontWeight]*opentype.Font
	faces  map[faceKey]font.Face
}

func newCardFonts() (*cardFonts, error) {
	cf := &cardFonts{parsed: map[fontWeight]*opentype.Font{}, faces: map[faceKey]font.Face{}}
	for w, files := range cardFontFiles {
		var lastErr error
		for _, f := range files {
			b, err := assets.ReadFile(cardFontDir + f)
			if err != nil {
				lastErr = err
				continue
			}
			ft, err := opentype.Parse(b)
			if err != nil {
				lastErr = err
				continue
			}
			cf.parsed[w] = ft
			lastErr = nil
			break
		}
		if lastErr != nil {
			return nil, fmt.Errorf("weather card: Inter font not found in %s (tried %v): %w", cardFontDir, files, lastErr)
		}
	}
	return cf, nil
}

func (cf *cardFonts) face(w fontWeight, px float64) (font.Face, error) {
	px *= fontSizeScale
	key := faceKey{w, int(math.Round(px * 100))}
	if f, ok := cf.faces[key]; ok {
		return f, nil
	}
	f, err := opentype.NewFace(cf.parsed[w], &opentype.FaceOptions{
		Size:    px,
		DPI:     72,
		Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, err
	}
	cf.faces[key] = f
	return f, nil
}

// ----------------------------------------------------------------- card ----

type align int

const (
	alignLeft align = iota
	alignCenter
	alignRight
)

type card struct {
	dc    *gg.Context
	S     float64
	W, H  float64
	fonts *cardFonts
	rain  int     // rainNone, rainLight, rainModerate or rainStorm
	snow  int     // snowNone, snowLight, snowModerate or snowHeavy
	cover float64 // 0 clear sky .. 1 overcast
	err   error
}

func newCard(h float64) (*card, error) {
	cf, err := newCardFonts()
	if err != nil {
		return nil, err
	}
	return &card{
		dc:    gg.NewContext(int(cardW*cardScale), int(h*cardScale)),
		S:     cardScale,
		W:     cardW,
		H:     h,
		fonts: cf,
	}, nil
}

func (c *card) s(v float64) float64 { return v * c.S }

// textWidth returns the ink width of s in design units.
func (c *card) textWidth(s string, w fontWeight, size float64) float64 {
	face, err := c.fonts.face(w, size*c.S)
	if err != nil {
		return 0
	}
	b, _ := font.BoundString(face, s)
	return float64(b.Max.X-b.Min.X) / 64 / c.S
}

// text draws s with its ink aligned to x and its baseline at y (design units).
func (c *card) text(s string, x, baseline float64, w fontWeight, size, alpha float64, al align) {
	if s == "" || c.err != nil {
		return
	}
	face, err := c.fonts.face(w, size*c.S)
	if err != nil {
		c.err = err
		return
	}
	b, _ := font.BoundString(face, s)
	minX, maxX := float64(b.Min.X)/64, float64(b.Max.X)/64
	px := c.s(x)
	switch al {
	case alignLeft:
		px -= minX
	case alignRight:
		px -= maxX
	case alignCenter:
		px -= (minX + maxX) / 2
	}
	c.dc.SetFontFace(face)
	c.dc.SetRGBA(1, 1, 1, alpha)
	c.dc.DrawString(s, px, c.s(baseline))
}

// fitSize shrinks size so s fits in maxW, never going below minScale*size (so
// a single pathologically long run of text can't shrink to the point of
// becoming illegible). Pass a lower minScale for text whose box is narrow
// relative to how long real-world values for it tend to run (e.g. a full
// weather condition sentence), and 0.6 — the long-standing default for
// titles/labels — everywhere else.
func (c *card) fitSize(s string, w fontWeight, size, maxW, minScale float64) float64 {
	tw := c.textWidth(s, w, size)
	if tw <= maxW || tw == 0 {
		return size
	}
	return math.Max(size*minScale, size*maxW/tw)
}

func (c *card) truncate(s string, w fontWeight, size, maxW float64) string {
	if c.textWidth(s, w, size) <= maxW {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		t := strings.TrimRightFunc(string(r), unicode.IsSpace) + "..."
		if c.textWidth(t, w, size) <= maxW {
			return t
		}
	}
	return s
}

func (c *card) roundRect(x, y, w, h, r float64, col color.Color) {
	c.dc.SetColor(col)
	c.dc.DrawRoundedRectangle(c.s(x), c.s(y), c.s(w), c.s(h), c.s(r))
	c.dc.Fill()
}

// icon draws the weather icon using the bundled PNG icon set
// (pymouse/assets/icons/weather/), resampled to size.
func (c *card) icon(code int, cx, cy, size float64) {
	if c.err != nil {
		return
	}
	px := int(math.Round(c.s(size)))
	img := GetIconImageSized(code, px)
	c.dc.DrawImageAnchored(img, int(math.Round(c.s(cx))), int(math.Round(c.s(cy))), 0.5, 0.5)
}

// ------------------------------------------------------------- palettes ----

type rgb struct{ r, g, b float64 }

func hexRGB(h string) rgb {
	var r, g, b int
	fmt.Sscanf(strings.TrimPrefix(h, "#"), "%02x%02x%02x", &r, &g, &b)
	return rgb{float64(r) / 255, float64(g) / 255, float64(b) / 255}
}

func mixRGB(a, b rgb, t float64) rgb {
	t = clamp01(t)
	return rgb{a.r + (b.r-a.r)*t, a.g + (b.g-a.g)*t, a.b + (b.b-a.b)*t}
}

func (c rgb) rgba(a float64) color.Color {
	return color.NRGBA{uint8(c.r*255 + .5), uint8(c.g*255 + .5), uint8(c.b*255 + .5), uint8(a*255 + .5)}
}

type palette struct{ top, bottom rgb }

func mixPalette(a, b palette, t float64) palette {
	return palette{mixRGB(a.top, b.top, t), mixRGB(a.bottom, b.bottom, t)}
}

var (
	palDay       = palette{hexRGB("#0B54B1"), hexRGB("#39A0E9")} // normal.svg
	palGolden    = palette{hexRGB("#2F5FA8"), hexRGB("#8C86B4")} // the warm light comes from the glow
	palNight     = palette{hexRGB("#0E1240"), hexRGB("#3A2B7A")}
	palDeepNight = palette{hexRGB("#010206"), hexRGB("#080A18")}
	palRain      = palette{hexRGB("#C2C2C2"), hexRGB("#5E5E5E")} // rain.svg
	palStorm     = palette{hexRGB("#8E949C"), hexRGB("#3A3E44")}
	palSnow      = palette{hexRGB("#E3EBF5"), hexRGB("#9DB1C7")}
	palFog       = palette{hexRGB("#C9CFD6"), hexRGB("#8A939D")}
	palDarkMix   = palette{hexRGB("#1C1E24"), hexRGB("#0F1013")}
)

// ----------------------------------------------------------- conditions ----

type condKind int

const (
	condClear condKind = iota
	condCloudy
	condRain
	condStorm
	condSnow
	condFog
)

// classifyIcon groups the weather.com icon codes (0-47).
func classifyIcon(code int) condKind {
	switch code {
	case 0, 1, 2, 3, 4, 17, 35, 37, 38, 47:
		return condStorm
	case 5, 6, 7, 8, 10, 13, 14, 15, 16, 25, 41, 42, 43, 46:
		return condSnow
	case 9, 11, 12, 18, 39, 40, 45:
		return condRain
	case 19, 20, 21, 22:
		return condFog
	case 26, 27, 28:
		return condCloudy
	}
	return condClear
}

func (k condKind) precipitating() bool {
	return k == condRain || k == condStorm || k == condSnow || k == condFog
}

// deepNight goes from 0 at the end of dusk to 1 once the sun is far below the
// horizon.
func deepNight(alt float64) float64 { return clamp01((-8 - alt) / 16) }

// skyPalette follows the real light (sun altitude) and is then overridden by
// the current conditions: rain, storm, snow and fog get their own grey skies.
func skyPalette(sky SkyState, cond condKind) palette {
	alt := sky.Altitude
	var base palette
	switch {
	case alt >= 26:
		base = palDay
	case alt >= 12:
		base = mixPalette(palGolden, palDay, (alt-12)/14)
	case alt >= -0.833:
		base = palGolden
	case alt >= -8:
		base = mixPalette(palNight, palGolden, (alt+8)/7.167)
	default:
		base = mixPalette(palNight, palDeepNight, deepNight(alt))
	}

	var grey palette
	switch cond {
	case condCloudy:
		grey = palette{hexRGB("#6F7987"), hexRGB("#A3ABB5")}
	case condRain:
		grey = palRain
	case condStorm:
		grey = palStorm
	case condSnow:
		grey = palSnow
	case condFog:
		grey = palFog
	default:
		return base
	}
	daylight := clamp01((alt + 3) / 6)
	dark := mixPalette(grey, palDarkMix, 0.7)
	dark = mixPalette(dark, palDeepNight, deepNight(alt))
	return mixPalette(dark, grey, daylight)
}

// -------------------------------------------------------- sun and moon ----

// compositeLayer draws a layer onto the card with an opacity.
func (c *card) compositeLayer(layer image.Image, x, y int, alpha float64) {
	b := layer.Bounds()
	out := image.NewNRGBA(b)
	for py := b.Min.Y; py < b.Max.Y; py++ {
		for px := b.Min.X; px < b.Max.X; px++ {
			n := color.NRGBAModel.Convert(layer.At(px, py)).(color.NRGBA)
			n.A = uint8(float64(n.A)*alpha + .5)
			out.SetNRGBA(px, py, n)
		}
	}
	c.dc.DrawImage(out, x, y)
}

// celestialBody draws the (blurred, like the design) sun or moon.
func (c *card) celestialBody(cx, cy, r float64, alpha float64, moon bool) {
	if alpha <= 0.01 {
		return
	}
	const sigma = 2.2 // soft edge without washing out the small disc
	pad := math.Ceil(sigma*3) + 2
	half := r + pad
	size := int(math.Ceil(c.s(half * 2)))
	lay := gg.NewContext(size, size)

	ctr := c.s(half)
	if moon {
		// Crescent = disc minus an offset disc.
		grad := gg.NewLinearGradient(ctr-c.s(r), ctr-c.s(r), ctr+c.s(r), ctr+c.s(r))
		grad.AddColorStop(0, color.NRGBA{250, 248, 235, 255})
		grad.AddColorStop(1, color.NRGBA{205, 214, 235, 255})
		lay.SetFillStyle(grad)
		lay.DrawCircle(ctr, ctr, c.s(r))
		lay.Fill()
		hole := gg.NewContext(size, size)
		hole.SetRGBA(0, 0, 0, 1)
		hole.DrawCircle(ctr+c.s(r*0.55), ctr-c.s(r*0.3), c.s(r*0.9))
		hole.Fill()
		subtractMask(lay, hole)
	} else {
		// Same gradient as the design: #F9C947 -> #FAE54D, slightly diagonal.
		grad := gg.NewLinearGradient(ctr-c.s(r*0.33), ctr-c.s(r), ctr, ctr+c.s(r))
		grad.AddColorStop(0, color.NRGBA{0xF9, 0xC9, 0x47, 255})
		grad.AddColorStop(1, color.NRGBA{0xFA, 0xE5, 0x4D, 255})
		lay.SetFillStyle(grad)
		lay.DrawCircle(ctr, ctr, c.s(r))
		lay.Fill()
	}

	blurred := imaging.Blur(lay.Image(), sigma*c.S)
	c.compositeLayer(blurred, int(math.Round(c.s(cx-half))), int(math.Round(c.s(cy-half))), alpha)
}

// subtractMask removes from base's alpha the alpha of hole.
func subtractMask(base, hole *gg.Context) {
	b := base.Image().(*image.RGBA)
	h := hole.Image().(*image.RGBA)
	bb := b.Bounds()
	for y := bb.Min.Y; y < bb.Max.Y; y++ {
		for x := bb.Min.X; x < bb.Max.X; x++ {
			ha := float64(h.RGBAAt(x, y).A) / 255
			if ha == 0 {
				continue
			}
			p := b.RGBAAt(x, y)
			k := 1 - ha
			p.R, p.G, p.B, p.A = uint8(float64(p.R)*k), uint8(float64(p.G)*k), uint8(float64(p.B)*k), uint8(float64(p.A)*k)
			b.SetRGBA(x, y, p)
		}
	}
}

// drawSky paints the gradient and the sun/moon at the position that matches
// the local time.
func (c *card) drawSky(sky SkyState, cond condKind, opacityMul float64, temperature, humidity int) {
	pal := skyPalette(sky, cond)
	grad := gg.NewLinearGradient(0, 0, 0, c.s(c.H))
	grad.AddColorStop(0, pal.top.rgba(1))
	grad.AddColorStop(1, pal.bottom.rgba(1))
	c.dc.SetFillStyle(grad)
	c.dc.DrawRectangle(0, 0, c.s(c.W), c.s(c.H))
	c.dc.Fill()
	c.drawTwilightGlow(sky, cond)

	if !cond.precipitating() {
		x, y := celestialPosition(sky.Frac)
		if sky.IsDay {
			if x, y, visible := sunDiscPosition(sky); visible {
				c.celestialBody(x, y, 20, sunAlpha(sky.Altitude)*opacityMul, false)
			}
		} else {
			a := 0.32
			if cond == condCloudy {
				a = 0.20
			}
			c.celestialBody(x, y, 11, a*opacityMul, true)
		}
	}
	c.drawClouds(sky)
	c.drawStreet(sky, cond, opacityMul)
	c.gradeSunlight(sky, cond)
	c.drawScrim()
	c.drawGlassDrops()
	c.blurBackground(cond, temperature, humidity)
}

// sunlightTint is the colour of the low sun and how strongly it takes over the
// scene: deep orange on the horizon, turning yellow as the sun climbs and
// vanishing once daylight is neutral.
func sunlightTint(alt float64) (tint rgb, strength float64) {
	orange, yellow := hexRGB("#FF7A2A"), hexRGB("#FFC45C")
	tint = mixRGB(orange, yellow, (alt-3)/11)
	tint = mixRGB(tint, hexRGB("#FFE9B0"), (alt-14)/14)
	rise := clamp01((alt + 6) / 6)  // starts in the twilight
	fall := 1 - clamp01((alt-4)/26) // gone at 30 degrees
	return tint, 0.64 * rise * math.Pow(fall, 1.2)
}

// gradeSunlight washes sky, houses, road and lamps with the sunlight colour. It
// keeps each pixel's brightness, and is stronger towards the horizon.
func (c *card) gradeSunlight(sky SkyState, cond condKind) {
	tint, strength := sunlightTint(sky.Altitude)
	switch {
	case cond.precipitating():
		strength *= 0.12
	case cond == condCloudy || c.cover >= 1:
		strength *= 0.3
	}
	if strength <= 0.005 {
		return
	}
	img := c.dc.Image().(*image.RGBA)
	b := img.Bounds()
	tintLum := 0.3*tint.r + 0.59*tint.g + 0.11*tint.b
	want := [3]float64{tint.r, tint.g, tint.b}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		k := strength * (0.5 + 0.5*clamp01(float64(y)/(float64(b.Max.Y)*0.55)))
		for x := b.Min.X; x < b.Max.X; x++ {
			i := img.PixOffset(x, y)
			p := img.Pix[i : i+3 : i+3]
			lum := 0.3*float64(p[0]) + 0.59*float64(p[1]) + 0.11*float64(p[2])
			// A little extra exposure so the orange glows instead of muddying.
			gain := (lum*(1+0.55*strength) + 34*strength) / tintLum
			for n := 0; n < 3; n++ {
				v := float64(p[n])*(1-k) + want[n]*gain*k
				p[n] = uint8(math.Max(0, math.Min(255, v)))
			}
		}
	}
}

// calculateDewPoint estimates dew point in Celsius using the Magnus formula.
// Relative humidity is clamped to avoid invalid logarithms from bad API data.
func calculateDewPoint(temperatureC, relativeHumidity float64) float64 {
	rh := math.Max(1, math.Min(100, relativeHumidity)) / 100
	const a, b = 17.625, 243.04
	gamma := math.Log(rh) + (a*temperatureC)/(b+temperatureC)
	return (b * gamma) / (a - gamma)
}

// blurBackground applies a very subtle Gaussian blur to the complete scene
// after the sky, weather effects and street have been composed. Text, icons
// and information panels are drawn later, so they remain perfectly sharp.
func (c *card) blurBackground(cond condKind, temperature, humidity int) {
	if c == nil || c.dc == nil || c.S <= 0 {
		return
	}

	// Keep the normal scene crisp. In fog, increase blur according to the
	// temperature/dew-point depression: the closer the air is to saturation,
	// the denser the visible fog and the stronger the atmospheric softening.
	sigma := 0.12 * c.S
	if cond == condFog && humidity > 0 && humidity <= 100 {
		dewPoint := calculateDewPoint(float64(temperature), float64(humidity))
		spread := math.Max(0, float64(temperature)-dewPoint)
		// Full fog contribution near saturation, fading smoothly to zero
		// once the temperature is about 6°C above the dew point.
		fogStrength := clamp01(1 - spread/6)
		sigma += 0.48 * c.S * fogStrength
	}
	if sigma <= 0 {
		return
	}

	img := c.dc.Image()
	blurred := imaging.Blur(img, sigma)
	bounds := img.Bounds()
	draw.Draw(c.dc.Image().(*image.RGBA), bounds, blurred, bounds.Min, draw.Src)
}

// drawScrim darkens the sides slightly so the white text stays readable over
// the light house walls.
func (c *card) drawScrim() {
	for _, side := range [][2]float64{{c.W, c.W - 230}, {0, 300}} {
		g := gg.NewLinearGradient(c.s(side[0]), 0, c.s(side[1]), 0)
		g.AddColorStop(0, color.NRGBA{8, 12, 28, 105})
		g.AddColorStop(1, color.NRGBA{8, 12, 28, 0})
		c.dc.SetFillStyle(g)
		c.dc.DrawRectangle(c.s(math.Min(side[0], side[1])), 0, c.s(math.Abs(side[1]-side[0])), c.s(c.H))
		c.dc.Fill()
	}
}

// drawTwilightGlow paints dawn and dusk colours around the point of the
// horizon where the sun is, so the warm side of the sky follows it.
func (c *card) drawTwilightGlow(sky SkyState, cond condKind) {
	strength := twilight(sky.Altitude)
	if cond != condClear {
		strength *= 0.3
	}
	if strength <= 0 {
		return
	}
	x, y, visible := sunDiscPosition(sky)
	if !visible {
		return
	}
	y = math.Min(135, y+18)
	a := func(v float64) uint8 { return uint8(v * strength) }
	g := gg.NewRadialGradient(c.s(x), c.s(y), 0, c.s(x), c.s(y), c.s(270))
	g.AddColorStop(0, color.NRGBA{255, 214, 120, a(255)})
	g.AddColorStop(0.18, color.NRGBA{255, 150, 66, a(235)})
	g.AddColorStop(0.45, color.NRGBA{232, 98, 92, a(140)})
	g.AddColorStop(0.75, color.NRGBA{150, 84, 140, a(50)})
	g.AddColorStop(1, color.NRGBA{150, 84, 140, 0})
	c.dc.SetFillStyle(g)
	c.dc.DrawRectangle(0, 0, c.s(c.W), c.s(c.H))
	c.dc.Fill()
}

// twilight is 1 around sunrise/sunset and fades out on both sides.
func twilight(alt float64) float64 { return clamp01((11 - math.Abs(alt-1)) / 9) }

// ------------------------------------------------------------- clouds ----

// cloudCover maps the weather.com icon code to how much of the sky is covered.
func cloudCover(code int) float64 {
	switch {
	case code == 33 || code == 34: // fair
		return 0.3
	case code == 29 || code == 30: // partly cloudy
		return 0.55
	case classifyIcon(code) != condClear:
		return 1
	}
	return 0
}

func valueNoise(x, y float64) float64 {
	x0, y0 := math.Floor(x), math.Floor(y)
	fx, fy := x-x0, y-y0
	fx, fy = fx*fx*(3-2*fx), fy*fy*(3-2*fy)
	h := func(dx, dy float64) float64 { return noise(int(x0+dx), int(y0+dy)) }
	top := h(0, 0) + (h(1, 0)-h(0, 0))*fx
	bot := h(0, 1) + (h(1, 1)-h(0, 1))*fx
	return top + (bot-top)*fy
}

func fbm(x, y float64) float64 {
	sum, amp := 0.0, 0.5
	for i := 0; i < 5; i++ {
		sum += amp * valueNoise(x, y)
		x, y = x*2.03+11.7, y*2.03+5.3
		amp *= 0.5
	}
	return sum / 0.969
}

// partlyCloudOpacity keeps the loose clouds faint so they don't fight the text.
const partlyCloudOpacity = 0.22

// drawClouds paints a cloud layer seen in perspective: separate, lit cumulus
// when partly cloudy and a closed grey ceiling when overcast.
func (c *card) drawClouds(sky SkyState) {
	if c.cover <= 0 {
		return
	}
	overcast := c.cover >= 1
	day := clamp01((sky.Altitude + 6) / 18)
	dusk := twilight(sky.Altitude)
	sx, sy, sunVisible := sunDiscPosition(sky)
	if !sunVisible {
		sx, sy = -10000, -10000 // no local sunset glow when the sun is behind the camera
	}

	light, shade := hexRGB("#B4C6E2"), hexRGB("#6F89B4")
	if overcast {
		light, shade = hexRGB("#BCC2CA"), hexRGB("#5C6470")
		if c.rain == rainStorm {
			light, shade = hexRGB("#858B95"), hexRGB("#2C313B")
		}
	}
	night := hexRGB("#171A26")
	nightShade := hexRGB("#05060B")
	light, shade = mixRGB(night, light, day), mixRGB(nightShade, shade, day)

	w, h := int(cardW), int(math.Min(c.H, 180))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	threshold := 0.64 - 0.24*c.cover
	for y := 0; y < h; y++ {
		depth := math.Max(22, 195-float64(y))
		for x := 0; x < w; x++ {
			sample := func(dy float64) float64 {
				d := math.Max(22, depth-dy)
				u, v := (float64(x)-300)/d*3.4, 620/d
				warp := fbm(u*0.7+9, v*0.7+4)
				return fbm(u+warp*1.3, v+warp*0.9)
			}
			n := sample(0)
			var alpha, lit float64
			if overcast {
				alpha = 1
				lit = clamp01((n - 0.3) * 2.3)
			} else {
				alpha = clamp01((n - threshold) / 0.14)
				alpha = alpha * alpha * (3 - 2*alpha)
				// Tops catch the light, bases stay in shadow.
				lit = clamp01(0.62 + (n-sample(9))*5)
			}
			if alpha <= 0 {
				continue
			}
			col := mixRGB(shade, light, lit)
			if dusk > 0 {
				near := clamp01(1 - math.Hypot(float64(x)-sx, (float64(y)-sy)*1.6)/330)
				warm := mixRGB(hexRGB("#B5617A"), hexRGB("#FFB066"), lit)
				amount := dusk * (0.25 + 0.7*near)
				if overcast {
					amount *= 0.35
				}
				col = mixRGB(col, warm, amount)
			}
			// Thin out towards the horizon.
			if !overcast {
				alpha *= clamp01((168-float64(y))/55) * partlyCloudOpacity
			}
			img.SetNRGBA(x, y, color.NRGBA{uint8(col.r * 255), uint8(col.g * 255), uint8(col.b * 255), uint8(alpha * 255)})
		}
	}
	big := imaging.Resize(img, w*int(c.S), h*int(c.S), imaging.Linear)
	c.dc.DrawImage(big, 0, 0)
}

// solarScreenPosition projects the astronomical sun direction through the same
// pinhole camera used by the 3D street. The camera looks along +Z (north in the
// scene's current compass convention), +X points east/right, and the horizon
// is the camera's vanishing line at camY. A sun behind the camera must not be
// folded back onto the visible sky: doing so makes the disk disagree with the
// direction that lights the houses.
func solarScreenPosition(sky SkyState) (x, y float64, visible bool) {
	az := rad(sky.Azimuth - cameraAzimuth)
	alt := rad(sky.Altitude)
	forward := math.Cos(az)
	right := math.Sin(az)
	// A small positive epsilon avoids an enormous projection at the exact
	// edge of the camera frustum. Behind-camera directions are genuinely
	// outside this view and are intentionally not rendered.
	if forward <= 0.015 || sky.Altitude < -0.833 {
		return 0, 0, false
	}
	x = camX + camF*(right/forward)
	y = camY - camF*(math.Tan(alt)/forward)
	return x, y, x >= -40 && x <= cardW+40 && y >= -80 && y <= 190
}

func mixLamp(a, b color.NRGBA, t float64) color.NRGBA {
	t = clamp01(t)
	return color.NRGBA{uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t), uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t), uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t), a.A}
}

func streetLampState(sky SkyState, index int) (level, white float64) {
	if sky.Now.IsZero() || sky.Sunrise.IsZero() || sky.Sunset.IsZero() {
		return 0, 0
	}
	if sky.IsDay {
		return 0, 0
	}
	// Deterministic per-position relay variation within the requested ranges.
	duskDelay := time.Duration(8+index%6) * time.Minute
	dawnLead := time.Duration(10+(index*3)%7) * time.Minute
	now := sky.Now
	var switchOn, switchOff time.Time
	if now.Before(sky.Sunrise) {
		// Before dawn, the preceding sunset belongs to the previous date.
		switchOn = sky.Sunset.Add(-24*time.Hour + duskDelay)
		switchOff = sky.Sunrise.Add(-dawnLead)
	} else {
		// After dusk, the next sunrise belongs to the following date.
		switchOn = sky.Sunset.Add(duskDelay)
		switchOff = sky.Sunrise.Add(24*time.Hour - dawnLead)
	}
	if now.Before(switchOn) || !now.Before(switchOff) {
		return 0, 0
	}
	// Intensity and colour ramp together: faint yellow when the relay closes,
	// pure white at full power 75 minutes after sunset. Each relay starts 8–13
	// minutes after sunset, so the ramp lasts the remaining 62–67 minutes.
	ramp := (75 * time.Minute) - duskDelay
	white = clamp01(float64(now.Sub(switchOn)) / float64(ramp))
	level = 0.2 + 0.8*white
	if mins := switchOff.Sub(now).Minutes(); mins < 5 {
		level *= clamp01(mins / 5)
	}
	return clamp01(level), white
}

// ------------------------------------------------------------- camera ----
//
// The street is a small 3D world seen through a pinhole camera.
// Units are metres: X grows to the right, Y up, Z away from the viewer.

const (
	camX = 300.0 // vanishing point, in card design units
	camY = 137.0
	camF = 300.0 // focal length, design units
	camH = 4.5   // eye height
	// Bearing of the street camera, clockwise from true north. At 25 degrees the
	// sun moves from the left walls to the right ones around 10:50 in June and
	// around 12:15 in December (Piracicaba).
	cameraAzimuth = 25.0
	zNear         = 7.0
	zFar          = 120.0
	facadeX       = 9.0

	// Brightness of houses and road; lower values let the text stand out more.
	// The sky never shows through them.
	streetLevelDay   = 0.64
	streetLevelNight = 0.34
)

type v3 struct{ x, y, z float64 }
type v2 struct{ x, y float64 }

func unit(v v3) v3 {
	n := math.Sqrt(v.x*v.x + v.y*v.y + v.z*v.z)
	return v3{v.x / n, v.y / n, v.z / n}
}

func project(p v3) v2 {
	z := math.Max(p.z, 0.5)
	return v2{camX + camF*p.x/z, camY - camF*(p.y-camH)/z}
}

type scene struct {
	dc      *gg.Context
	lights  *gg.Context // lamp light, composited after the street is faded
	rain    int
	snow    int
	S       float64
	sky     SkyState
	day     float64 // 0 night .. 1 full daylight
	night   float64 // how much artificial light shows
	sun     v3      // unit vector towards the sun
	direct  float64 // strength of direct sunlight (0 when overcast)
	haze    color.NRGBA
	fogMul  float64
	wet     bool
	snowing bool
	// overcast hides the moon, so it casts no shadows.
	overcast bool
	cond     condKind
	height   float64 // card height, design units
	houses   []house
}

func (s *scene) path(pts []v2) {
	s.dc.NewSubPath()
	s.dc.MoveTo(pts[0].x*s.S, pts[0].y*s.S)
	for _, p := range pts[1:] {
		s.dc.LineTo(p.x*s.S, p.y*s.S)
	}
	s.dc.ClosePath()
}

func (s *scene) poly2(col color.NRGBA, pts ...v2) {
	s.path(pts)
	s.dc.SetColor(col)
	s.dc.Fill()
}

func (s *scene) poly(col color.NRGBA, pts ...v3) {
	q := make([]v2, len(pts))
	for i, p := range pts {
		q[i] = project(p)
	}
	s.poly2(col, q...)
}

func (s *scene) line(col color.NRGBA, width float64, a, b v2) {
	s.dc.SetColor(col)
	s.dc.SetLineWidth(width * s.S)
	s.dc.DrawLine(a.x*s.S, a.y*s.S, b.x*s.S, b.y*s.S)
	s.dc.Stroke()
}

func (s *scene) line3(col color.NRGBA, metres float64, a, b v3) {
	w := math.Max(0.35, camF*metres/math.Max(1, (a.z+b.z)/2))
	s.line(col, w, project(a), project(b))
}

func (s *scene) glow(c2 v2, r float64, col color.NRGBA) {
	g := gg.NewRadialGradient(c2.x*s.S, c2.y*s.S, 0, c2.x*s.S, c2.y*s.S, r*s.S)
	edge := col
	edge.A = 0
	mid := col
	mid.A = col.A / 3
	g.AddColorStop(0, col)
	g.AddColorStop(0.4, mid)
	g.AddColorStop(1, edge)
	s.dc.SetFillStyle(g)
	s.dc.DrawCircle(c2.x*s.S, c2.y*s.S, r*s.S)
	s.dc.Fill()
}

// noise is a deterministic pseudo random value in [0,1).
func noise(a, b int) float64 {
	v := math.Sin(float64(a)*127.1+float64(b)*311.7) * 43758.5453
	return v - math.Floor(v)
}

// lit shades a surface colour according to its normal, the time of day and the
// distance from the viewer (atmospheric perspective).
func (s *scene) lit(base color.NRGBA, normal v3, z float64) color.NRGBA {
	dot := math.Max(0, normal.x*s.sun.x+normal.y*s.sun.y+normal.z*s.sun.z)
	amb := 0.26 + 0.62*s.day
	// Surfaces facing the sky get more ambient light than walls.
	amb *= 1 + 0.12*math.Max(0, normal.y)
	dif := 0.55 * dot * s.direct
	cool := 1 - s.day
	ch := func(v uint8, sunTint, nightTint float64) float64 {
		return math.Min(255, float64(v)*(amb*(1-cool*(1-nightTint))+dif*sunTint))
	}
	out := color.NRGBA{
		uint8(ch(base.R, 1.08, 0.72)),
		uint8(ch(base.G, 1.0, 0.82)),
		uint8(ch(base.B, 0.86, 1.18)),
		base.A,
	}
	// Keep atmospheric perspective subtle so distant facades retain their material colours.
	fog := clamp01((z-35)/125) * s.fogMul * 0.45
	return mixLamp(out, s.haze, fog)
}

// ------------------------------------------------------------- houses ----

type house struct {
	side       int     // -1 left, +1 right
	z0, z1     float64 // near and far depth
	x          float64 // distance of the facade from the street axis
	h, roof    float64
	wall, tile color.NRGBA
	seed       int
}

var wallColors = []color.NRGBA{
	{226, 196, 152, 255}, // ochre
	{196, 118, 92, 255},  // terracotta
	{150, 178, 176, 255}, // faded teal
	{232, 224, 208, 255}, // cream
	{178, 152, 172, 255}, // mauve
	{214, 164, 104, 255}, // mustard
}

var tileColors = []color.NRGBA{
	{164, 74, 52, 255},
	{138, 62, 48, 255},
	{176, 90, 58, 255},
}

func buildHouses() []house {
	var out []house
	for _, side := range []int{-1, 1} {
		z, i := 8.5, 0
		if side > 0 {
			z = 9.2
		}
		for z < 75 {
			k := i*7 + side*3 + 20
			depth := 5.5 + 3*noise(k, 1)
			out = append(out, house{
				side: side,
				z0:   z,
				z1:   z + depth,
				x:    facadeX + 1.3*noise(k, 2),
				h:    5.4 + 2.6*noise(k, 3),
				roof: 1.1 + 0.9*noise(k, 4),
				wall: wallColors[(i*5+side+7)%len(wallColors)],
				tile: tileColors[(i+side+3)%len(tileColors)],
				seed: k,
			})
			z += depth + 0.25
			i++
		}
	}
	// Painter's algorithm: farthest first.
	sort.Slice(out, func(a, b int) bool { return out[a].z0 > out[b].z0 })
	return out
}

// Corrugated fibre cement roof: how far it sticks out over the street, the
// distance between waves and their height (metres).
const (
	eaveOut   = 0.6
	eavePitch = 0.62
	eaveWave  = 0.07
)

// eaveY is the height of the wavy edge of the roof of h at depth z.
func eaveY(h house, z, wave float64) float64 {
	return h.h + 0.1 + wave*math.Sin(2*math.Pi*(z-h.z0)/eavePitch)
}

// drawRoof lays the corrugated sheets, ending in a thin wavy edge.
func (s *scene) drawRoof(h house) {
	sd := float64(h.side)
	zm := (h.z0 + h.z1) / 2
	edge, ridge := sd*(h.x-eaveOut), sd*(h.x+3.5)
	top := h.h + h.roof
	up := v3{-sd * 0.45, 0.89, 0}
	crest := s.lit(color.NRGBA{150, 142, 132, 255}, up, zm)
	trough := s.lit(color.NRGBA{100, 92, 88, 255}, up, zm)
	step := eavePitch / 8
	var lip []v3
	for z := h.z0; z < h.z1-1e-6; z += step {
		z1 := math.Min(h.z1, z+step)
		a, b := eaveY(h, z, eaveWave), eaveY(h, z1, eaveWave)
		col := mixLamp(trough, crest, 0.5+0.5*math.Sin(2*math.Pi*((z+z1)/2-h.z0)/eavePitch))
		s.poly(col, v3{edge, a, z}, v3{ridge, top + a - h.h, z}, v3{ridge, top + b - h.h, z1}, v3{edge, b, z1})
		lip = append(lip, v3{edge, a, z})
	}
	lip = append(lip, v3{edge, eaveY(h, h.z1, eaveWave), h.z1})
	// Thickness of the sheet, weathered and dark.
	dark := s.lit(color.NRGBA{58, 52, 50, 255}, v3{-sd, 0, 0}, zm)
	for i := 1; i < len(lip); i++ {
		s.line3(dark, 0.05, lip[i-1], lip[i])
	}
	if s.snowing {
		s.poly(color.NRGBA{240, 245, 252, 170}, v3{edge, h.h + 0.2, h.z0}, v3{ridge, top + 0.15, h.z0}, v3{ridge, top + 0.15, h.z1}, v3{edge, h.h + 0.2, h.z1})
	}
}

// drawRoofWater pours rain off the valleys of the corrugated roof: scattered
// drips in light rain, thin broken streams in moderate rain and, at most, a
// medium flow in a storm.
func (s *scene) drawRoofWater(h house) {
	if s.rain == rainNone || h.z0 > 45 {
		return
	}
	sd := float64(h.side)
	every := []int{0, 3, 2, 1}[s.rain]           // one valley in this many pours
	fill := []float64{0, 0.3, 0.6, 0.85}[s.rain] // how unbroken the stream is
	width := []float64{0, 0.018, 0.026, 0.04}[s.rain]
	water := color.NRGBA{205, 224, 242, []uint8{0, 150, 160, 170}[s.rain]}

	for i, z := 0, h.z0+0.75*eavePitch; z < h.z1; i, z = i+1, z+eavePitch {
		if (i+h.seed)%every != 0 {
			continue
		}
		top := eaveY(h, z, eaveWave)
		reach := 0.12 + 0.05*float64(s.rain) + 0.08*noise(h.seed, i)
		// The water leaves the edge and falls in a curve towards the street.
		at := func(t float64) v3 {
			return v3{sd * (h.x - eaveOut - reach*t), top - (top-0.18)*t*t, z}
		}
		const parts = 22
		for k := 0; k < parts; k++ {
			if noise(h.seed+i*31, k) > fill {
				continue
			}
			t0, t1 := float64(k)/parts, float64(k+1)/parts
			if s.rain != rainStorm {
				t1 = t0 + 0.6/parts
			}
			s.line3(water, width*(0.7+0.6*noise(i, k+h.seed)), at(t0), at(t1))
		}
		// Splash where it hits the sidewalk.
		foot := at(1)
		p := project(foot)
		ring := camF * (0.06 + 0.05*float64(s.rain)) / z
		s.dc.SetColor(water)
		s.dc.SetLineWidth(0.4 * s.S)
		s.dc.DrawEllipse(p.x*s.S, p.y*s.S, ring*s.S, ring*0.3*s.S)
		s.dc.Stroke()
		for k := 0; k < 2*s.rain; k++ {
			dx := (noise(k, i+h.seed) - 0.5) * 0.5
			dy := 0.05 + 0.22*noise(i, k+71)
			s.line3(water, 0.016, v3{foot.x + dx*0.4, foot.y, z}, v3{foot.x + dx, foot.y + dy, z})
		}
	}
}

// facadeQuad returns a rectangle lying on the street facade of h, pushed out
// (d>0, towards the street) or in (d<0) by d metres.
func (h house) facadeQuad(z0, z1, y0, y1, d float64) []v3 {
	x := float64(h.side) * (h.x - d)
	return []v3{{x, y0, z0}, {x, y1, z0}, {x, y1, z1}, {x, y0, z1}}
}

func (s *scene) drawHouse(h house) {
	sd := float64(h.side)
	inner := sd * h.x
	outer := sd * (h.x + 7)
	nStreet := v3{-sd, 0, 0}
	nFront := v3{0, 0, -1}
	zm := (h.z0 + h.z1) / 2

	// Solid attic under the roof. The slope is seen almost edge-on, and without
	// this the sky shows behind it and it looks like a loose plank.
	var attic []v2
	for _, z := range []float64{h.z0, h.z1} {
		for _, p := range []v3{
			{sd * (h.x - eaveOut), eaveY(h, z, eaveWave), z}, {inner, h.h - 0.1, z},
			{sd * (h.x + 3.5), h.h + h.roof, z}, {outer, h.h - 0.1, z},
		} {
			attic = append(attic, project(p))
		}
	}
	s.poly2(s.lit(color.NRGBA{84, 76, 72, 255}, v3{-sd * 0.45, 0.89, 0}, zm), convexHull(attic)...)

	// Gable end facing the viewer.
	front := s.lit(h.wall, nFront, h.z0)
	ridgeX := sd * (h.x + 3.5)
	s.poly(front, v3{inner, 0, h.z0}, v3{inner, h.h, h.z0}, v3{ridgeX, h.h + h.roof, h.z0}, v3{outer, h.h, h.z0}, v3{outer, 0, h.z0})

	// Street facade.
	wall := s.lit(h.wall, nStreet, zm)
	s.poly(wall, h.facadeQuad(h.z0, h.z1, 0, h.h, 0)...)

	// Plaster stains and a few exposed bricks break up the flat colour.
	if h.z0 < 35 {
		brick := s.lit(color.NRGBA{150, 82, 62, 150}, nStreet, zm)
		for i := 0; i < 22; i++ {
			z := h.z0 + 0.2 + noise(h.seed, i*2)*(h.z1-h.z0-0.8)
			y := 0.9 + noise(h.seed, i*2+1)*noise(h.seed, i+40)*(h.h-1.6)
			s.poly(brick, h.facadeQuad(z, z+0.38, y, y+0.13, 0)...)
		}
	}

	// Dark stone plinth.
	s.poly(s.lit(color.NRGBA{112, 104, 102, 255}, nStreet, zm), h.facadeQuad(h.z0, h.z1, 0, 0.75, 0.05)...)
	// Corner pilaster with its own side face.
	trim := color.NRGBA{236, 226, 208, 255}
	s.poly(s.lit(trim, nStreet, zm), h.facadeQuad(h.z0, h.z0+0.28, 0.75, h.h, 0.1)...)

	s.drawOpenings(h)

	// Concrete beam on top of the wall.
	s.poly(s.lit(trim, nStreet, zm), h.facadeQuad(h.z0, h.z1, h.h-0.12, h.h+0.04, 0.03)...)

	s.drawRoof(h)

	// Splash grime near the ground.
	for i := 1; i <= 4; i++ {
		s.poly(color.NRGBA{40, 28, 20, 14}, h.facadeQuad(h.z0, h.z1, 0.75, 0.75+0.22*float64(i), 0.02)...)
	}
	// Rain pipe with a lit edge.
	pipeX := sd * (h.x - 0.14)
	s.line3(s.lit(color.NRGBA{72, 76, 82, 255}, nStreet, zm), 0.13, v3{pipeX, 0.1, h.z1 - 0.15}, v3{pipeX, h.h - 0.2, h.z1 - 0.15})
	s.line3(s.lit(color.NRGBA{170, 176, 182, 200}, nStreet, zm), 0.035, v3{pipeX, 0.1, h.z1 - 0.19}, v3{pipeX, h.h - 0.2, h.z1 - 0.19})
	// Wrought iron balcony on some upper floors.
	if h.seed%3 != 0 && h.z0 < 45 {
		za, zb := h.z0+0.5, h.z1-0.5
		out := sd * (h.x - 0.82)
		deckTop, deckBottom := 3.38, 3.18
		deck := s.lit(color.NRGBA{190, 180, 166, 255}, v3{0, 1, 0}, zm)
		fascia := s.lit(color.NRGBA{112, 103, 96, 255}, nStreet, zm)
		// Solid balcony floor, projecting slab and two visible thickness faces.
		s.poly(deck, v3{inner, deckTop, za - 0.12}, v3{out, deckTop, za - 0.12}, v3{out, deckTop, zb + 0.12}, v3{inner, deckTop, zb + 0.12})
		s.poly(fascia, v3{out, deckBottom, za - 0.12}, v3{out, deckTop, za - 0.12}, v3{out, deckTop, zb + 0.12}, v3{out, deckBottom, zb + 0.12})
		s.poly(s.lit(color.NRGBA{150, 140, 130, 255}, v3{0, 0, -1}, zm), v3{inner, deckBottom, za - 0.12}, v3{out, deckBottom, za - 0.12}, v3{out, deckTop, za - 0.12}, v3{inner, deckTop, za - 0.12})
		for _, z := range []float64{za + 0.12, zb - 0.12} {
			s.poly(fascia, v3{out, 0.15, z}, v3{out + sd*0.12, 0.15, z}, v3{out + sd*0.12, deckBottom, z}, v3{out, deckBottom, z})
			s.line3(s.lit(color.NRGBA{190, 180, 166, 255}, nStreet, zm), 0.12, v3{out, deckBottom, z}, v3{out, 4.25, z})
		}
		s.poly(s.lit(color.NRGBA{214, 204, 188, 255}, nStreet, zm), h.facadeQuad(za, zb, 3.36, 3.5, 0.65)...)
		iron := s.lit(color.NRGBA{46, 44, 52, 255}, nStreet, zm)
		for z := za; z <= zb; z += 0.22 {
			s.line3(iron, 0.035, v3{out, 3.5, z}, v3{out, 4.3, z})
		}
		s.line3(iron, 0.07, v3{out, 4.3, za}, v3{out, 4.3, zb})
		s.line3(iron, 0.05, v3{inner, 4.3, za}, v3{out, 4.3, za})
	}

	// Ambient occlusion where the wall meets the sidewalk.
	s.line3(color.NRGBA{10, 8, 14, 110}, 0.16, v3{inner, 0, h.z0}, v3{inner, 0, h.z1})
}

func (s *scene) drawOpenings(h house) {
	sd := float64(h.side)
	nStreet := v3{-sd, 0, 0}
	depth := h.z1 - h.z0
	bays := 2
	if depth > 7 {
		bays = 3
	}
	bay := (depth - 0.4) / float64(bays)
	doorBay := h.seed % bays
	stone := color.NRGBA{222, 212, 194, 255}
	wood := color.NRGBA{104, 70, 50, 255}

	for b := 0; b < bays; b++ {
		zc := h.z0 + 0.4 + bay*(float64(b)+0.5)
		for floor := 0; floor < 2; floor++ {
			w, y0, y1 := 1.15, 1.35, 2.85
			if floor == 1 {
				y0, y1 = 3.55, math.Min(5.0, h.h-0.55)
			}
			isDoor := floor == 0 && b == doorBay
			if isDoor {
				w, y0, y1 = 1.2, 0.15, 2.8
			}
			za, zb := zc-w/2, zc+w/2

			// Stone frame.
			s.poly(s.lit(stone, nStreet, zc), h.facadeQuad(za-0.14, zb+0.14, y0-0.08, y1+0.16, 0.06)...)
			// Recess: dark hole, plus the far jamb that the viewer can see.
			s.poly(s.lit(color.NRGBA{34, 30, 40, 255}, nStreet, zc), h.facadeQuad(za, zb, y0, y1, 0.07)...)

			if isDoor {
				s.poly(s.lit(wood, nStreet, zc), h.facadeQuad(za+0.08, zb-0.14, y0, y1-0.1, 0.075)...)
				dark := s.lit(color.NRGBA{62, 40, 30, 255}, nStreet, zc)
				s.line3(dark, 0.04, v3{sd * (h.x - 0.08), y0, zc}, v3{sd * (h.x - 0.08), y1 - 0.1, zc})
				for _, py := range []float64{0.5, 1.6} {
					s.poly(dark, h.facadeQuad(za+0.2, zc-0.1, py, py+0.75, 0.08)...)
					s.poly(dark, h.facadeQuad(zc+0.08, zb-0.24, py, py+0.75, 0.08)...)
				}
				// Step.
				x := sd * (h.x - 0.55)
				s.poly(s.lit(stone, v3{0, 1, 0}, zc), v3{sd * h.x, 0.17, za - 0.1}, v3{x, 0.17, za - 0.1}, v3{x, 0.17, zb + 0.1}, v3{sd * h.x, 0.17, zb + 0.1})
				s.poly(s.lit(stone, nStreet, zc), h.facadeQuad(za-0.1, zb+0.1, 0, 0.17, 0.55)...)
				continue
			}

			// Glass: reflects the sky by day, glows warm in some rooms at night.
			on := noise(h.seed+b*13, floor*5+2) > 0.55
			glass := mixLamp(color.NRGBA{28, 36, 56, 255}, color.NRGBA{132, 170, 200, 255}, s.day)
			if on {
				glass = mixLamp(glass, color.NRGBA{255, 196, 108, 255}, s.night)
			}
			s.poly(glass, h.facadeQuad(za+0.08, zb-0.14, y0+0.06, y1-0.06, 0.075)...)
			if !on || s.night < 0.3 {
				// Diagonal reflection.
				s.poly(color.NRGBA{255, 255, 255, uint8(14 + 40*s.day)}, v3{sd * (h.x - 0.08), y0 + 0.1, za + 0.15}, v3{sd * (h.x - 0.08), y1 - 0.1, za + 0.55}, v3{sd * (h.x - 0.08), y1 - 0.1, za + 0.8}, v3{sd * (h.x - 0.08), y0 + 0.1, za + 0.4})
			}
			// Wooden mullions.
			frame := s.lit(color.NRGBA{92, 66, 56, 255}, nStreet, zc)
			x := sd * (h.x - 0.09)
			s.line3(frame, 0.07, v3{x, y0, zc - 0.03}, v3{x, y1, zc - 0.03})
			s.line3(frame, 0.05, v3{x, y0 + (y1-y0)*0.62, za}, v3{x, y0 + (y1-y0)*0.62, zb})
			// Sill that sticks out of the wall.
			ox := sd * (h.x - 0.3)
			s.poly(s.lit(color.NRGBA{70, 60, 62, 255}, v3{0, -1, 0}, zc), v3{sd * h.x, y0 - 0.2, za - 0.18}, v3{ox, y0 - 0.14, za - 0.18}, v3{ox, y0 - 0.14, zb + 0.18}, v3{sd * h.x, y0 - 0.2, zb + 0.18})
			s.poly(s.lit(stone, nStreet, zc), h.facadeQuad(za-0.18, zb+0.18, y0-0.14, y0, 0.3)...)

			if s.night > 0.3 && on && h.z0 < 40 {
				s.glow(project(v3{sd * (h.x - 0.1), (y0 + y1) / 2, zc}), camF*1.6/zc, color.NRGBA{255, 184, 96, uint8(48 * s.night)})
			}
		}
	}
}

// ------------------------------------------------------------ horizon ----

// drawChurch creates a compact, perspective-projected church with a nave,
// pitched roof, front gable, bell tower, buttresses and recessed openings.
// churchLit applies directional sunlight more strongly than the generic scene
// material shader. This prevents the cathedral's large ambient fill from
// making every wall look sunlit even while its cast shadow is visible nearby.
func (s *scene) churchLit(base color.NRGBA, normal v3, z float64) color.NRGBA {
	c := s.lit(base, normal, z)
	if !s.sky.IsDay || s.direct <= 0.025 {
		return c
	}
	nLen := math.Sqrt(normal.x*normal.x + normal.y*normal.y + normal.z*normal.z)
	if nLen < 1e-9 {
		return c
	}
	dot := (normal.x*s.sun.x + normal.y*s.sun.y + normal.z*s.sun.z) / nLen
	// A face turned away from the sun receives only bounced/ambient light.
	// Smooth the terminator to avoid a harsh binary switch between polygons.
	directFacing := clamp01((dot + 0.10) / 0.62)
	factor := 0.76 + 0.24*directFacing
	scale := func(v uint8) uint8 { return uint8(math.Max(0, math.Min(255, float64(v)*factor))) }
	c.R, c.G, c.B = scale(c.R), scale(c.G), scale(c.B)
	return c
}

func (s *scene) drawChurch(origin v3, width, length, wallH float64) {
	// Reinterpret the skyline church as the Neo-Romanesque Cathedral of
	// Santo Antonio in Piracicaba: a symmetrical facade, twin towers,
	// round-arched portals and a central rose window.
	x0, x1 := origin.x-width/2, origin.x+width/2
	z0, z1 := origin.z, origin.z+length
	cx := (x0 + x1) / 2
	ridge := wallH + 1.75

	limestone := color.NRGBA{222, 215, 198, 255}
	stoneLight := color.NRGBA{239, 231, 213, 255}
	stoneShadow := color.NRGBA{170, 161, 145, 255}
	roofTile := color.NRGBA{139, 66, 54, 255}
	roofDark := color.NRGBA{105, 48, 43, 255}
	dark := color.NRGBA{38, 39, 45, 255}
	metal := color.NRGBA{190, 166, 119, 255}

	// Main nave: side walls, rear wall and front gable are independent faces.
	s.poly(s.churchLit(limestone, v3{1, 0, 0}, (z0+z1)/2),
		v3{x1, 0, z0}, v3{x1, wallH, z0}, v3{x1, wallH, z1}, v3{x1, 0, z1})
	s.poly(s.churchLit(stoneShadow, v3{0, 0, 1}, z1),
		v3{x0, 0, z1}, v3{x1, 0, z1}, v3{x1, wallH, z1},
		v3{cx, ridge, z1}, v3{x0, wallH, z1})
	s.poly(s.churchLit(limestone, v3{0, 0, -1}, z0),
		v3{x0, 0, z0}, v3{x0, wallH, z0}, v3{cx, ridge, z0},
		v3{x1, wallH, z0}, v3{x1, 0, z0})

	// Two roof planes with visible eaves and a continuous ridge.
	s.poly(s.churchLit(roofTile, v3{-0.55, 0.82, -0.1}, z0),
		v3{x0 - 0.38, wallH, z0 - 0.22}, v3{cx, ridge, z0 - 0.22},
		v3{cx, ridge, z1 + 0.22}, v3{x0 - 0.38, wallH, z1 + 0.22})
	s.poly(s.churchLit(roofDark, v3{0.55, 0.82, -0.1}, z0),
		v3{cx, ridge, z0 - 0.22}, v3{x1 + 0.38, wallH, z0 - 0.22},
		v3{x1 + 0.38, wallH, z1 + 0.22}, v3{cx, ridge, z1 + 0.22})

	// Horizontal string courses and corner pilasters give the facade depth.
	frontN := v3{0, 0, -1}
	for _, x := range []float64{x0 + 0.22, x1 - 0.22} {
		s.poly(s.churchLit(stoneLight, frontN, z0),
			v3{x - 0.12, 0, z0 - 0.10}, v3{x + 0.12, 0, z0 - 0.10},
			v3{x + 0.12, wallH, z0 - 0.10}, v3{x - 0.12, wallH, z0 - 0.10})
	}
	for _, y := range []float64{1.0, wallH - 0.28} {
		s.poly(s.churchLit(stoneLight, frontN, z0-0.1),
			v3{x0 + 0.1, y, z0 - 0.12}, v3{x1 - 0.1, y, z0 - 0.12},
			v3{x1 - 0.1, y + 0.16, z0 - 0.12}, v3{x0 + 0.1, y + 0.16, z0 - 0.12})
	}

	// Do not paint a projected tower silhouette over the facade here. The
	// previous flat polygon could extend beyond the nave gable and become a
	// dark shape in the sky around both towers. The tower geometry itself
	// already provides the correct occlusion at this distant scale.

	// Three recessed round-arched portals. The polygonal arch is deliberately
	// faceted at this distant scale but remains a true projected 3D opening.
	drawArch := func(xc, yBase, w, h float64, door bool) {
		z := z0 - 0.16
		r := w / 2
		pts := []v3{
			{xc - r, yBase, z}, {xc - r, yBase + h*0.68, z},
			{xc - r*0.86, yBase + h*0.84, z}, {xc - r*0.5, yBase + h*0.96, z},
			{xc, yBase + h, z}, {xc + r*0.5, yBase + h*0.96, z},
			{xc + r*0.86, yBase + h*0.84, z}, {xc + r, yBase + h*0.68, z},
			{xc + r, yBase, z},
		}
		s.poly(s.churchLit(stoneLight, frontN, z0),
			v3{xc - r - 0.13, yBase - 0.10, z + 0.035}, v3{xc - r - 0.13, yBase + h*0.68, z + 0.035},
			v3{xc - r*0.9, yBase + h*0.88, z + 0.035}, v3{xc, yBase + h + 0.13, z + 0.035},
			v3{xc + r*0.9, yBase + h*0.88, z + 0.035}, v3{xc + r + 0.13, yBase + h*0.68, z + 0.035},
			v3{xc + r + 0.13, yBase - 0.10, z + 0.035})
		s.poly(s.churchLit(dark, frontN, z), pts...)
		if door {
			s.poly(s.churchLit(color.NRGBA{105, 69, 49, 255}, frontN, z),
				v3{xc - r + 0.12, yBase, z - 0.015}, v3{xc - r + 0.12, yBase + h*0.67, z - 0.015},
				v3{xc, yBase + h - 0.12, z - 0.015}, v3{xc + r - 0.12, yBase + h*0.67, z - 0.015},
				v3{xc + r - 0.12, yBase, z - 0.015})
		}
	}
	drawArch(cx, 0.18, 1.45, 2.65, true)
	drawArch(cx-2.45, 0.18, 1.05, 2.2, false)
	drawArch(cx+2.45, 0.18, 1.05, 2.2, false)

	// Central rose window: concentric stone rings and radial tracery.
	roseCenter := project(v3{cx, wallH * 0.66, z0 - 0.19})
	roseR := camF * 0.78 / z0
	s.dc.SetColor(s.churchLit(stoneLight, frontN, z0))
	s.dc.DrawCircle(roseCenter.x*s.S, roseCenter.y*s.S, roseR*s.S)
	s.dc.Fill()
	s.dc.SetColor(s.churchLit(color.NRGBA{74, 91, 111, 255}, frontN, z0))
	s.dc.DrawCircle(roseCenter.x*s.S, roseCenter.y*s.S, roseR*0.78*s.S)
	s.dc.Fill()
	s.dc.SetColor(s.churchLit(metal, frontN, z0))
	s.dc.SetLineWidth(0.55 * s.S)
	for i := 0; i < 8; i++ {
		a := 2 * math.Pi * float64(i) / 8
		s.dc.DrawLine(roseCenter.x*s.S, roseCenter.y*s.S,
			(roseCenter.x+math.Cos(a)*roseR*0.72)*s.S,
			(roseCenter.y+math.Sin(a)*roseR*0.72)*s.S)
	}
	s.dc.Stroke()

	// Twin square bell towers, symmetrically flanking the nave. Each has
	// separate front/side walls, belfry apertures, cornices, pyramidal roof
	// planes and a metal finial/cross.
	towerW := 2.05
	towerBase := wallH - 0.15
	towerTop := wallH + 3.55
	towerCenters := []float64{x0 + 1.18, x1 - 1.18}
	for ti, tx := range towerCenters {
		tx0, tx1 := tx-towerW/2, tx+towerW/2
		frontZ := chTowerZ
		sx, sn := tx1, 1.0
		if tx > cx {
			sx, sn = tx0, -1.0
		}
		s.poly(s.churchLit(stoneShadow, v3{sn, 0, 0}, z0),
			v3{sx, 0, frontZ}, v3{sx, towerTop, frontZ},
			v3{sx, towerTop, z0 + 1.65}, v3{sx, 0, z0 + 1.65})
		s.poly(s.churchLit(stoneLight, frontN, frontZ),
			v3{tx0, 0, frontZ}, v3{tx0, towerTop, frontZ},
			v3{tx1, towerTop, frontZ}, v3{tx1, 0, frontZ})
		// Tower base and upper cornices project beyond the wall.
		for _, y := range []float64{towerBase, wallH + 1.55, towerTop - 0.18} {
			s.poly(s.churchLit(stoneLight, frontN, frontZ-0.05),
				v3{tx0 - 0.13, y, frontZ - 0.05}, v3{tx1 + 0.13, y, frontZ - 0.05},
				v3{tx1 + 0.13, y + 0.14, frontZ - 0.05}, v3{tx0 - 0.13, y + 0.14, frontZ - 0.05})
		}
		// Tall recessed belfry arch.
		drawTowerArch := func(y0, h float64) {
			w := 0.82
			z := frontZ - 0.075
			s.poly(s.churchLit(dark, frontN, z),
				v3{tx - w/2, y0, z}, v3{tx - w/2, y0 + h*0.65, z},
				v3{tx - w*0.35, y0 + h*0.86, z}, v3{tx, y0 + h, z},
				v3{tx + w*0.35, y0 + h*0.86, z}, v3{tx + w/2, y0 + h*0.65, z},
				v3{tx + w/2, y0, z})
			s.line3(s.churchLit(stoneLight, frontN, z), 0.10,
				v3{tx - w/2 - 0.10, y0, z - 0.025}, v3{tx - w/2 - 0.10, y0 + h*0.65, z - 0.025})
			s.line3(s.churchLit(stoneLight, frontN, z), 0.10,
				v3{tx + w/2 + 0.10, y0, z - 0.025}, v3{tx + w/2 + 0.10, y0 + h*0.65, z - 0.025})
		}
		drawTowerArch(wallH+1.72, 1.45)

		// A hypothetical clock face on the left-hand tower, visible from the
		// street. It is an added design detail, not a claim about the real tower.
		if ti == 0 {
			cc := project(v3{tx, wallH + 0.88, frontZ - 0.12})
			cr := camF * 0.47 / frontZ
			s.dc.SetColor(s.churchLit(color.NRGBA{235, 228, 209, 255}, frontN, frontZ))
			s.dc.DrawCircle(cc.x*s.S, cc.y*s.S, cr*s.S)
			s.dc.Fill()
			s.dc.SetColor(s.churchLit(color.NRGBA{74, 66, 57, 255}, frontN, frontZ))
			s.dc.SetLineWidth(0.65 * s.S)
			s.dc.DrawCircle(cc.x*s.S, cc.y*s.S, cr*0.88*s.S)
			s.dc.Stroke()
			for i := 0; i < 12; i++ {
				a := 2 * math.Pi * float64(i) / 12
				x1 := cc.x + math.Sin(a)*cr*0.70
				y1 := cc.y - math.Cos(a)*cr*0.70
				x2 := cc.x + math.Sin(a)*cr*0.82
				y2 := cc.y - math.Cos(a)*cr*0.82
				s.line(color.NRGBA{65, 58, 51, 255}, 0.45, v2{x1, y1}, v2{x2, y2})
			}
			// Clock hands: 10:10 for a readable, conventional display.
			s.line(color.NRGBA{52, 48, 44, 255}, 0.9, cc, v2{cc.x - cr*0.27, cc.y - cr*0.34})
			s.line(color.NRGBA{52, 48, 44, 255}, 0.7, cc, v2{cc.x + cr*0.38, cc.y - cr*0.18})
		}

		// Four triangular roof planes form a compact pyramidal cap.
		apex := v3{tx, towerTop + 1.65, z0 + 0.62}
		s.drawTowerCap(tx, roofTile, roofDark)
		s.line3(s.churchLit(metal, v3{0, 1, 0}, z0), 0.09,
			apex, v3{tx, towerTop + 2.45, z0 + 0.62})
		s.line3(s.churchLit(metal, frontN, z0), 0.08,
			v3{tx, towerTop + 2.10, z0 + 0.62}, v3{tx, towerTop + 2.75, z0 + 0.62})
		s.line3(s.churchLit(metal, frontN, z0), 0.07,
			v3{tx - 0.24, towerTop + 2.50, z0 + 0.62}, v3{tx + 0.24, towerTop + 2.50, z0 + 0.62})
	}

	// Snow rests on the exposed roof planes and tower caps instead of appearing
	// only on the street. The translucent layer follows the same 3D planes.
	if s.snowing {
		a := uint8(95 + 45*maxInt(1, s.snow))
		snowCap := color.NRGBA{235, 243, 250, a}
		s.poly(snowCap,
			v3{x0 - 0.34, wallH + 0.10, z0 - 0.20},
			v3{cx, ridge + 0.10, z0 - 0.20},
			v3{cx, ridge + 0.10, z1 + 0.20},
			v3{x0 - 0.34, wallH + 0.10, z1 + 0.20})
		s.poly(snowCap,
			v3{cx, ridge + 0.10, z0 - 0.20},
			v3{x1 + 0.34, wallH + 0.10, z0 - 0.20},
			v3{x1 + 0.34, wallH + 0.10, z1 + 0.20},
			v3{cx, ridge + 0.10, z1 + 0.20})
		for _, tx := range towerCenters {
			s.poly(snowCap,
				v3{tx - towerW/2 - 0.18, towerTop + 0.025, z0 - 0.16},
				v3{tx, towerTop + 0.025, z0 - 0.16},
				v3{tx, towerTop + 0.025, z0 + 0.62})
		}
	}

	// A small stone cross crowns the central gable.
	s.line3(s.churchLit(metal, frontN, z0), 0.10,
		v3{cx, ridge, z0 - 0.24}, v3{cx, ridge + 1.15, z0 - 0.24})
	s.line3(s.churchLit(metal, frontN, z0), 0.08,
		v3{cx - 0.35, ridge + 0.78, z0 - 0.24}, v3{cx + 0.35, ridge + 0.78, z0 - 0.24})
}

// drawCellTower models a lattice telecom mast with legs, cross-bracing and
// antenna panels. The geometry is deliberately fine so it reads at distance.
func (s *scene) drawCellTower(base v3, height float64) {
	col := s.lit(color.NRGBA{91, 99, 105, 230}, v3{1, 0, 0}, base.z)
	w := 0.85
	corners := [4]v3{{base.x - w, 0, base.z}, {base.x + w, 0, base.z}, {base.x + w, 0, base.z + 1.6}, {base.x - w, 0, base.z + 1.6}}
	for i := range corners {
		top := corners[i]
		top.y = height
		s.line3(col, 0.075, corners[i], top)
	}
	for y := 1.0; y < height-0.5; y += 2.1 {
		t := y / height
		ww := w*(1-t) + 0.12*t
		for _, zoff := range []float64{0, 1.6} {
			s.line3(col, 0.045, v3{base.x - ww, y, base.z + zoff}, v3{base.x + ww, y + 2.1, base.z + zoff})
			s.line3(col, 0.045, v3{base.x + ww, y, base.z + zoff}, v3{base.x - ww, y + 2.1, base.z + zoff})
		}
	}
	for _, side := range []float64{-1, 1} {
		x := base.x + side*0.28
		s.poly(s.lit(color.NRGBA{190, 198, 202, 230}, v3{side, 0, 0}, base.z), v3{x, height * 0.55, base.z + 0.25}, v3{x, height * 0.82, base.z + 0.25}, v3{x, height * 0.82, base.z + 1.25}, v3{x, height * 0.55, base.z + 1.25})
	}
	for _, y := range []float64{height * 0.48, height * 0.88} {
		s.line3(col, 0.07, v3{base.x - 1.15, y, base.z + 0.8}, v3{base.x + 1.15, y, base.z + 0.8})
	}
}

// ------------------------------------------------------------- ground ----

func (s *scene) drawGround(bottom float64) {
	// Nearest depth needed to reach the bottom edge of the card.
	zb := camF * camH / (bottom - camY + 8)
	up := v3{0, 1, 0}
	strip := func(col color.NRGBA, x0, x1, y, z0, z1 float64) {
		s.poly(col, v3{x0, y, z0}, v3{x0, y, z1}, v3{x1, y, z1}, v3{x1, y, z0})
	}

	// Horizontal bands give the ground its fade into the distance.
	for z := zFar; z > zb; z /= 1.12 {
		z0 := math.Max(zb, z/1.12)
		strip(s.lit(color.NRGBA{156, 144, 134, 255}, up, z0), -40, 40, 0, z0, z+0.3)
		strip(s.lit(color.NRGBA{82, 82, 90, 255}, up, z0), -5.4, 5.4, 0, z0, z+0.3)
	}

	// Cobblestones, row by row, with staggered joints.
	row := 0
	for z := zb; z < 45; z, row = z+0.55, row+1 {
		for i, x := 0, -5.3+0.3*float64(row%2); x < 5.1; i, x = i+1, x+0.62 {
			t := noise(row, i)
			stone := color.NRGBA{uint8(92 + 46*t), uint8(90 + 44*t), uint8(96 + 40*t), 255}
			col := s.lit(stone, up, z)
			col.A = uint8(235 * clamp01((45-z)/22))
			p := project(v3{x + 0.28, 0, z + 0.25})
			if p.x < -20 || p.x > 620 {
				continue
			}
			rx, ry := camF*0.27/z, camF*camH*0.22/(z*z)
			s.dc.SetColor(col)
			s.dc.DrawRoundedRectangle((p.x-rx)*s.S, (p.y-ry)*s.S, 2*rx*s.S, 2*ry*s.S, math.Min(rx, ry)*0.7*s.S)
			s.dc.Fill()
			if s.day > 0.2 && z < 20 {
				s.line(color.NRGBA{255, 244, 224, uint8(46 * s.day)}, 0.45, v2{p.x - rx*0.6, p.y - ry*0.6}, v2{p.x + rx*0.6, p.y - ry*0.6})
			}
		}
	}

	// Raised curbs and sidewalk joints.
	for _, sd := range []float64{-1, 1} {
		s.poly(s.lit(color.NRGBA{92, 88, 90, 255}, v3{-sd, 0, 0}, 20), v3{sd * 5.4, 0, zb}, v3{sd * 5.4, 0.18, zb}, v3{sd * 5.4, 0.18, zFar}, v3{sd * 5.4, 0, zFar})
		strip(s.lit(color.NRGBA{205, 198, 184, 255}, up, 20), sd*5.4, sd*5.7, 0.18, zb, zFar)
		joint := s.lit(color.NRGBA{88, 80, 80, 150}, up, 25)
		for z := zb; z < 50; z += 1.4 {
			s.line3(joint, 0.04, v3{sd * 5.7, 0.02, z}, v3{sd * 10.4, 0.02, z})
		}
	}
	// A cross street separates the last houses from the church square.
	const near, far = 80.0, 100.0
	walk := s.lit(color.NRGBA{205, 198, 184, 255}, up, near)
	strip(s.lit(color.NRGBA{58, 58, 66, 255}, up, near), -40, 40, 0.2, near, far)
	strip(walk, -40, 40, 0.2, near-2, near)
	strip(walk, -40, 40, 0.2, far, far+3)
	// Crosswalk in line with the main street.
	for x := -4.9; x < 4.5; x += 1.5 {
		strip(s.lit(color.NRGBA{226, 224, 216, 255}, up, near), x, x+0.75, 0.21, near+1.5, near+6)
	}
	if s.snowing {
		s.drawSnowAccumulation(zb)
	}
}

// drawSnowAccumulation lays snow over the road, gutters and sidewalks. The
// distant layer is thin; foreground drifts are broader and irregular.
func (s *scene) drawSnowAccumulation(near float64) {
	intensity := s.snow
	if intensity < snowLight {
		intensity = snowLight
	}
	baseAlpha := []uint8{0, 145, 195, 235}[intensity]
	snow := color.NRGBA{232, 240, 248, baseAlpha}
	shade := color.NRGBA{190, 207, 224, uint8(90 + 45*intensity)}
	for z := 8.0; z < 82; z *= 1.075 {
		depthFade := clamp01((82 - z) / 48)
		w := 5.25 * (0.78 + 0.22*noise(int(z*3), 5))
		y := 0.035 + 0.012*noise(int(z*4), 6)
		s.poly(color.NRGBA{snow.R, snow.G, snow.B, uint8(float64(snow.A) * depthFade)},
			v3{-w, y, z}, v3{-w * 0.92, y + 0.008, z + 0.8}, v3{w * 0.92, y + 0.008, z + 0.8}, v3{w, y, z})
		if z < 34 {
			for _, side := range []float64{-1, 1} {
				x := side * (5.42 + 0.12*noise(int(z*2), int(side+4)))
				s.poly(shade, v3{x, 0.19, z}, v3{x + side*0.22, 0.205, z + 0.75}, v3{x + side*0.02, 0.205, z + 0.75}, v3{x - side*0.12, 0.19, z})
			}
		}
	}
	_ = near
}

// Moon shadows fade in between these elevations of the light (degrees).
const (
	shadowMinElevation  = 5.0
	shadowFullElevation = 18.0
)

// shadowLight returns the elevation (degrees) and opacity (0..255) of the moon
// shadows. They only show with a clear or partly cloudy sky, once it is dark.
func (s *scene) shadowLight() (elevation, alpha float64) {
	if s.overcast {
		return 0, 0
	}
	e := math.Asin(math.Max(-1, math.Min(1, s.sun.y))) * 180 / math.Pi
	t := clamp01((e - shadowMinElevation) / (shadowFullElevation - shadowMinElevation))
	dark := clamp01((-s.sky.Altitude - 4) / 8)
	return e, 20 * dark * t * t * (3 - 2*t)
}

// shadowOnGround projects a 3D point along the direction opposite the sun
// until it reaches the ground. The horizontal reach is capped only to keep
// dawn/dusk shadows inside the rendered neighbourhood.
func (s *scene) shadowOnGround(p v3) v3 {
	if s.sun.y <= 0.008 {
		return v3{p.x, 0.025, p.z}
	}
	t := p.y / s.sun.y
	// Keep distant architectural shadows close to their caster. The previous
	// 28 m cap made the church silhouette stretch across the foreground at
	// low solar elevations, where the projected ground is barely visible.
	if t > 60 {
		t = 60
	}
	return v3{p.x - s.sun.x*t, 0.025, p.z - s.sun.z*t}
}

// drawShadows casts each house onto the ground. All shadows go into one mask so
// that overlapping ones don't get darker twice.
func (s *scene) drawShadows(houses []house, bottom float64) {
	elevation, strength := s.shadowLight()
	alpha := uint8(strength)
	if alpha == 0 {
		return
	}
	w, h := s.dc.Width(), s.dc.Height()
	mask := gg.NewContext(w, h)
	m := *s
	m.dc = mask
	horiz := math.Hypot(s.sun.x, s.sun.z)
	if horiz < 1e-6 {
		return
	}
	// Shadow length per metre of height: cot(elevation).
	reach := 1 / math.Tan(rad(elevation))
	for _, hs := range houses {
		length := math.Min(14, hs.h*reach)
		dx, dz := -s.sun.x/horiz*length, -s.sun.z/horiz*length
		sd := float64(hs.side)
		base := []v2{{sd * hs.x, hs.z0}, {sd * hs.x, hs.z1}, {sd * (hs.x + 6), hs.z1}, {sd * (hs.x + 6), hs.z0}}
		pts := append([]v2{}, base...)
		for _, p := range base {
			pts = append(pts, v2{p.x + dx, p.y + dz}) // v2 = (X, Z) here
		}
		hull := convexHull(pts)
		q := make([]v3, len(hull))
		for i, p := range hull {
			q[i] = v3{p.x, 0, math.Max(zNear-3, p.y)}
		}
		m.poly(color.NRGBA{0, 0, 0, 255}, q...)
	}
	// Poles cast thin shadows along the same direction.
	for _, l := range lamps {
		length := math.Min(14, poleHeight*reach)
		px := l.side * poleX
		ex, ez := px-s.sun.x/horiz*length, math.Max(zNear-3, l.z-s.sun.z/horiz*length)
		m.poly(color.NRGBA{0, 0, 0, 255}, v3{px - 0.17, 0, l.z}, v3{px + 0.17, 0, l.z}, v3{ex + 0.11, 0, ez}, v3{ex - 0.11, 0, ez})
	}
	dst := s.dc.Image().(*image.RGBA)
	shade := image.NewUniform(color.NRGBA{14, 16, 38, alpha})
	draw.DrawMask(dst, dst.Bounds(), shade, image.Point{}, mask.Image(), image.Point{}, draw.Over)
}

func convexHull(p []v2) []v2 {
	sort.Slice(p, func(i, j int) bool { return p[i].x < p[j].x || (p[i].x == p[j].x && p[i].y < p[j].y) })
	cross := func(o, a, b v2) float64 { return (a.x-o.x)*(b.y-o.y) - (a.y-o.y)*(b.x-o.x) }
	var h []v2
	for pass := 0; pass < 2; pass++ {
		start := len(h)
		for i := range p {
			q := p[i]
			if pass == 1 {
				q = p[len(p)-1-i]
			}
			for len(h) >= start+2 && cross(h[len(h)-2], h[len(h)-1], q) <= 0 {
				h = h[:len(h)-1]
			}
			h = append(h, q)
		}
		h = h[:len(h)-1]
	}
	return h
}

// -------------------------------------------------------- street lamps ----

type lamp struct {
	side  float64
	z     float64
	index int
}

const (
	poleX      = 6.2
	poleHeight = 6.6
	headLen    = 1.8 // luminaire length, slightly oversized so it reads well
)

var lamps = []lamp{
	{-1, 10.5, 0}, {1, 10.5, 1},
	{-1, 16, 2}, {1, 16, 3},
	{-1, 26, 4}, {1, 26, 5},
	{-1, 46, 6}, {1, 46, 7},
	// Last poles, where the power lines end.
	{-1, 80, 8}, {1, 80, 9},
}

func (s *scene) lampLight(l lamp) (float64, color.NRGBA) {
	level, white := streetLampState(s.sky, l.index)
	col := mixLamp(color.NRGBA{255, 178, 48, 255}, color.NRGBA{255, 255, 255, 255}, white)
	return level, col
}

func (s *scene) drawLightPools() {
	for _, l := range lamps {
		level, col := s.lampLight(l)
		if level <= 0.01 {
			continue
		}

		// The fixture points diagonally over the road. A broad elliptical
		// footprint gives the light room to spread instead of looking like a
		// small, flat circle directly below the pole.
		cx := l.side * (poleX - 2.35)
		const rings = 16
		const radiusX = 5.2
		const radiusZ = 6.8
		for i := rings; i >= 1; i-- {
			t := float64(i) / rings
			rx, rz := radiusX*t, radiusZ*t
			pts := make([]v3, 48)
			for k := range pts {
				a := 2 * math.Pi * float64(k) / float64(len(pts))
				pts[k] = v3{cx + rx*math.Cos(a), 0.025, l.z + rz*math.Sin(a)}
			}
			// More energy near the centre, with a long, gradual falloff.
			c := col
			c.A = uint8(5.5 * level * (0.35 + 0.65*(1-t)))
			s.poly(c, pts...)
		}

		if s.wet {
			// A wider, softer reflection on wet paving.
			p := project(v3{cx, 0.025, l.z})
			for i := 6; i >= 1; i-- {
				f := float64(i) / 6
				c := col
				c.A = uint8(7 * level * f)
				s.dc.SetColor(c)
				s.dc.DrawEllipse(p.x*s.S, p.y*s.S,
					camF*0.13*f/l.z*s.S, camF*0.28*f/l.z*s.S)
				s.dc.Fill()
			}
		}
	}
}

// drawFacadeLampLight adds a warm, distance-attenuated light patch to the
// street-facing wall of each house reached by a nearby street lamp.
// It is rendered on the separate light layer so the wall illumination remains
// visible after the street itself is darkened for night-time rendering.
func (s *scene) drawFacadeLampLight(houses []house) {
	if s.night <= 0.01 {
		return
	}

	// The wall can receive direct lamp light up to two-thirds of the pole
	// height. The actual limit is reduced by the downward beam angle and the
	// horizontal distance between the luminaire and the facade.
	maxLitHeight := poleHeight * (2.0 / 3.0)

	for _, h := range houses {
		side := float64(h.side)
		wallX := side * (h.x - 0.025)

		for _, l := range lamps {
			if int(side) != int(l.side) {
				continue
			}
			level, _ := s.lampLight(l)
			if level <= 0.01 {
				continue
			}

			dx := math.Abs(h.x - (poleX - 2.35))
			if dx > 6.5 {
				continue
			}
			xAttenuation := math.Exp(-0.19 * dx)
			zStart := math.Max(h.z0, l.z-9.5)
			zEnd := math.Min(h.z1, l.z+9.5)
			if zEnd <= zStart {
				continue
			}

			// Approximate a downward-facing street luminaire. Farther walls
			// intersect the beam lower; never illuminate above 2/3 of the pole.
			horizontalDistance := math.Hypot(dx, 1.15)
			beamTop := poleHeight - horizontalDistance*0.30
			wallTop := math.Min(maxLitHeight, math.Max(0.8, beamTop))
			wallTop = math.Min(wallTop, h.h)
			if wallTop <= 0.05 {
				continue
			}

			const zStep = 0.65
			const yStep = 0.35
			for z0 := zStart; z0 < zEnd; z0 += zStep {
				z1 := math.Min(zEnd, z0+zStep)
				zMid := (z0 + z1) * 0.5
				zDistance := math.Abs(zMid - l.z)
				zAttenuation := math.Exp(-0.105 * zDistance)
				for y0 := 0.0; y0 < wallTop; y0 += yStep {
					y1 := math.Min(wallTop, y0+yStep)
					yMid := (y0 + y1) * 0.5
					// The beam is strongest below the luminaire and fades
					// smoothly toward the top of its reach.
					yAttenuation := 0.45 + 0.55*math.Exp(-0.075*yMid)
					verticalFade := clamp01((wallTop - yMid + 0.45) / 1.25)
					intensity := level * xAttenuation * zAttenuation * yAttenuation * verticalFade
					alpha := uint8(108 * clamp01(intensity))
					if alpha < 2 {
						continue
					}
					light := color.NRGBA{R: 255, G: 204, B: 145, A: alpha}
					s.poly(light,
						v3{wallX, y0, z0}, v3{wallX, y1, z0},
						v3{wallX, y1, z1}, v3{wallX, y0, z1},
					)
				}
			}
		}
	}
}

// drawLamp draws the pole, the arm and the luminaire. The luminaire outline is
// traced from a photo of the real fixture; coordinates are in photo pixels, with
// the end of the arm at (540, 505) and the head pointing to the right.
func (s *scene) drawLamp(l lamp) {
	level, lightCol := s.lampLight(l)
	dir := -l.side // the arm points towards the road
	px := l.side * poleX
	front := v3{0, 0, -1}
	paint := func(r, g, b uint8) color.NRGBA {
		return s.lit(color.NRGBA{r, g, b, 255}, v3{0, 0.45, -0.9}, l.z)
	}

	// Tapered concrete pole.
	concrete := s.lit(color.NRGBA{168, 164, 156, 255}, front, l.z)
	side := s.lit(color.NRGBA{108, 106, 102, 255}, front, l.z)
	top := poleHeight - 0.2
	s.poly(concrete, v3{px - 0.16, 0, l.z}, v3{px - 0.09, top, l.z}, v3{px + 0.09, top, l.z}, v3{px + 0.16, 0, l.z})
	s.poly(side, v3{px + dir*0.05, 0, l.z}, v3{px + dir*0.03, top, l.z}, v3{px + dir*0.09, top, l.z}, v3{px + dir*0.16, 0, l.z})
	// A house blocks direct sunlight reaching the pole when a ray from a
	// point on the pole towards the sun intersects that house's 3D bounds.
	// Draw the resulting dark bands on the pole itself, not on the road.
	if s.sky.IsDay && s.direct > 0.025 && s.sun.y > 0.01 && !s.cond.precipitating() {
		hx, rise, hz := s.sunRay()
		blockedAt := func(y float64, h house) bool {
			r := ray{x: px, y: y, z: l.z, dx: hx, dy: rise, dz: hz}
			// Use the house's real facade, eave and pitched-roof profile instead
			// of a rectangular volume. Balconies are separate occluders too.
			return h.blocks(r, eaveWave) || h.balconyBlocks(r)
		}

		const samples = 28
		for i := 0; i < samples; {
			y0 := top * float64(i) / samples
			blocked := false
			for _, house := range s.houses {
				if blockedAt(y0+top/(2*samples), house) {
					blocked = true
					break
				}
			}
			if !blocked {
				i++
				continue
			}
			start := i
			for i < samples {
				y := top * (float64(i) + 0.5) / samples
				ok := false
				for _, house := range s.houses {
					if blockedAt(y, house) {
						ok = true
						break
					}
				}
				if !ok {
					break
				}
				i++
			}
			y0, y1 := top*float64(start)/samples, top*float64(i)/samples
			shade := uint8(42 + 48*clamp01(s.direct))
			// The shadow lies on the camera-facing plane of the tapered post;
			// it must not span the full pole width like a painted black band.
			s.poly(color.NRGBA{35, 36, 43, shade},
				v3{px - 0.105, y0, l.z - 0.014}, v3{px + 0.105, y0, l.z - 0.014},
				v3{px + 0.062, y1, l.z - 0.014}, v3{px - 0.062, y1, l.z - 0.014})
		}
	}

	origin := project(v3{px + dir*1.05, poleHeight, l.z})
	k := camF * headLen / l.z / 830 // 830 = neck to tip in photo pixels
	at := func(u, v float64) v2 { return v2{origin.x + dir*(u-540)*k, origin.y + (v-505)*k} }
	quad := func(col color.NRGBA, uv ...float64) {
		pts := make([]v2, len(uv)/2)
		for i := range pts {
			pts[i] = at(uv[2*i], uv[2*i+1])
		}
		s.poly2(col, pts...)
	}

	// Arm: a thick tube that bends gently into the head.
	a := project(v3{px, poleHeight - 0.55, l.z})
	arm := paint(122, 108, 96)
	k1, k2 := at(200, 640), at(380, 540)
	end := at(560, 500)
	s.dc.MoveTo(a.x*s.S, a.y*s.S)
	s.dc.CubicTo(k1.x*s.S, k1.y*s.S, k2.x*s.S, k2.y*s.S, end.x*s.S, end.y*s.S)
	s.dc.SetColor(arm)
	s.dc.SetLineWidth(math.Max(0.6, 72*k) * s.S)
	s.dc.Stroke()

	// The loose cable that leaves the arm and climbs out of the picture.
	if l.z < 12 {
		wire := color.NRGBA{58, 54, 58, 220}
		from, mid := at(390, 515), at(1000, 0)
		t := (mid.y + 5) / math.Max(1, from.y-mid.y)
		out := v2{mid.x + (mid.x-from.x)*t, -5}
		s.line(wire, math.Max(0.35, 17*k), from, at(700, 270))
		s.line(wire, math.Max(0.35, 17*k), at(700, 270), mid)
		s.line(wire, math.Max(0.35, 17*k), mid, out)
	}

	// Clamp section on the arm, with the two thin terminals underneath.
	for _, u := range []float64{598, 660} {
		s.line(paint(160, 156, 146), math.Max(0.3, 14*k), at(u, 535), at(u+18, 608))
		s.line(paint(190, 186, 176), math.Max(0.35, 24*k), at(u+15, 596), at(u+18, 608))
	}
	quad(paint(140, 138, 142), 520, 468, 690, 410, 750, 430, 760, 478, 715, 505, 650, 530, 560, 552, 540, 535)

	// Head: stepped housing, hump behind the photocell and flat paddle tip.
	quad(paint(138, 134, 122), 688, 388, 705, 368, 780, 345, 900, 312, 975, 308, 1035, 330, 1075, 355, 1140, 375, 1255, 352, 1315, 350, 1364, 381, 1345, 397, 1150, 447, 1000, 485, 900, 502, 830, 503, 790, 488, 750, 465, 690, 420)
	// Paddle: warmer, weathered cover.
	quad(paint(146, 124, 98), 1020, 362, 1075, 357, 1140, 377, 1255, 354, 1314, 352, 1361, 381, 1343, 395, 1150, 444, 1035, 450)
	// Olive hump on top.
	quad(paint(134, 134, 100), 892, 320, 975, 309, 1070, 352, 1040, 362, 940, 350)
	// Belly in shadow, bluish from the sky bounce.
	quad(s.lit(color.NRGBA{98, 94, 122, 255}, front, l.z), 790, 440, 900, 455, 1030, 450, 1150, 430, 1343, 390, 1343, 397, 1150, 447, 1000, 485, 900, 502, 830, 503, 790, 488, 762, 468)
	// Seam between housing and paddle.
	s.line(paint(82, 68, 66), math.Max(0.3, 12*k), at(1015, 355), at(1000, 470))

	// Photocell: dark teal cylinder.
	quad(paint(118, 136, 164), 782, 318, 895, 305, 900, 335, 785, 352)
	// The photocell turns blue gradually with daylight. Only when that blue is
	// practically the colour of the sky behind it does it turn light blue.
	cellDay := clamp01((s.sky.Altitude + 6) / 14)
	cellDay = cellDay * cellDay * (3 - 2*cellDay)
	blue := color.NRGBA{80, 205, 255, 255}
	behind := at(840, 290)
	pal := skyPalette(s.sky, s.cond)
	bg := mixRGB(pal.top, pal.bottom, behind.y/s.height)
	dist := math.Sqrt(math.Pow(bg.r*255-float64(blue.R), 2) + math.Pow(bg.g*255-float64(blue.G), 2) + math.Pow(bg.b*255-float64(blue.B), 2))
	clash := clamp01((110 - dist) / 50)
	day := mixLamp(blue, color.NRGBA{196, 234, 255, 255}, clash)
	cell := mixLamp(color.NRGBA{5, 8, 14, 255}, day, cellDay)
	// Without direct sun it stays subdued.
	bright := s.brightnessAt(v3{px + dir*1.3, poleHeight + 0.2, l.z})
	dim := func(c color.NRGBA) color.NRGBA {
		return color.NRGBA{uint8(float64(c.R) * bright), uint8(float64(c.G) * bright), uint8(float64(c.B) * bright), c.A}
	}
	cell = dim(cell)
	quad(cell, 790, 322, 794, 272, 815, 260, 862, 254, 880, 268, 894, 312)
	rim := mixLamp(color.NRGBA{10, 13, 20, 190}, mixLamp(color.NRGBA{235, 250, 255, 255}, color.NRGBA{24, 52, 88, 255}, clash), cellDay)
	rim = dim(rim)
	outline := [][2]float64{{790, 322}, {794, 272}, {815, 260}, {862, 254}, {880, 268}, {894, 312}}
	for i := 1; i < len(outline); i++ {
		s.line(rim, math.Max(0.3, 9*k), at(outline[i-1][0], outline[i-1][1]), at(outline[i][0], outline[i][1]))
	}

	// LED window under the paddle.
	lens := s.lit(color.NRGBA{182, 186, 190, 255}, front, l.z)
	if level > 0.01 {
		lens = mixLamp(lens, lightCol, 0.55+0.45*level)
	}
	quad(lens, 1075, 458, 1325, 398, 1315, 408, 1150, 452, 1085, 470)
	if level <= 0.01 {
		return
	}

	// The light itself goes on its own layer so the fading doesn't dull it.
	solid := s.dc
	s.dc = s.lights
	defer func() { s.dc = solid }()

	// Soft cone of light: nested wedges, brighter towards the middle. The two
	// source points are sorted so the mirrored lamps don't cross the polygon.
	src := at(1190, 435)
	left, right := at(1080, 465), at(1330, 395)
	if left.x > right.x {
		left, right = right, left
	}
	ground := project(v3{l.side * (poleX - 2.2), 0, l.z})
	for i := 0; i < 5; i++ {
		t := 1 - 0.18*float64(i)
		half := camF * 4.0 * t / l.z
		beam := gg.NewLinearGradient(src.x*s.S, src.y*s.S, ground.x*s.S, ground.y*s.S)
		c0, c1 := lightCol, lightCol
		c0.A, c1.A = uint8(11*level), 0
		beam.AddColorStop(0, c0)
		beam.AddColorStop(1, c1)
		s.path([]v2{
			{src.x + (left.x-src.x)*t, src.y + (left.y-src.y)*t},
			{src.x + (right.x-src.x)*t, src.y + (right.y-src.y)*t},
			{ground.x + half, ground.y},
			{ground.x - half, ground.y},
		})
		s.dc.SetFillStyle(beam)
		s.dc.Fill()
	}

	halo := lightCol
	halo.A = uint8(125 * level)
	s.glow(src, 300*k, halo)
	core := lightCol
	core.A = uint8(255 * clamp01(0.3+0.75*level))
	quad(core, 1070, 462, 1335, 390, 1318, 418, 1155, 466, 1085, 480)
}

// drawWires hangs the power lines between consecutive poles.
func (s *scene) drawWires() {
	wire := color.NRGBA{26, 24, 30, 170}
	for _, sd := range []float64{-1, 1} {
		zs := []float64{6, 10.5, 16, 26, 46, 80}
		for i := 0; i < len(zs)-1; i++ {
			prev := v3{sd * poleX, poleHeight - 0.8, zs[i]}
			for k := 1; k <= 10; k++ {
				t := float64(k) / 10
				p := v3{prev.x, poleHeight - 0.8 - 1.4*t*(1-t), zs[i] + (zs[i+1]-zs[i])*t}
				s.line3(wire, 0.025, prev, p)
				prev = p
			}
		}
	}
}

// ------------------------------------------------------------ sunlight ----

// ray goes from a surface point towards the sun: (x, y, z) + t*(dx, dy, dz),
// with (dx, dz) of length 1, so dy is the tangent of the sun's elevation.
type ray struct{ x, y, z, dx, dy, dz float64 }

// slab narrows [t0, t1] to the part of o + t*d that lies between lo and hi.
func slab(o, d, lo, hi, t0, t1 float64) (float64, float64) {
	if math.Abs(d) < 1e-9 {
		if o < lo || o > hi {
			return 1, 0
		}
		return t0, t1
	}
	a, b := (lo-o)/d, (hi-o)/d
	if a > b {
		a, b = b, a
	}
	return math.Max(t0, a), math.Min(t1, b)
}

// roofLine is the height of the house outline at distance x from the street axis.
func (h house) roofLine(x float64) float64 {
	return h.h + h.roof*math.Max(0, 1-math.Abs(x-h.x-3.5)/3.5)
}

// blocks reports whether the house, with its roof, stops the ray. wave is the
// height of the waves on the roof edge as they show in the shadow.
func (h house) blocks(r ray, wave float64) bool {
	sd := float64(h.side)
	ox, dx := r.x*sd, r.dx*sd
	// From its own front wall or sidewalk only the eave overhead is in the way.
	if ox < h.x && ox >= h.x-eaveOut && r.z >= h.z0 && r.z <= h.z1 && dx < 0 {
		t := (ox - (h.x - eaveOut)) / -dx
		return r.y+r.dy*t >= shadowEdgeY(h, r.z+r.dz*t, wave, r.dy, r.dz)
	}
	t0, t1 := slab(ox, dx, h.x-eaveOut, h.x+7, 0.02, 1e4)
	t0, t1 = slab(r.z, r.dz, h.z0, h.z1, t0, t1)
	if t0 > t1 {
		return false
	}
	// The outline is linear between the walls and the ridge.
	below := func(t float64) bool {
		x := ox + dx*t
		top := shadowEdgeY(h, r.z+r.dz*t, wave, r.dy, r.dz)
		if x > h.x {
			top += h.roofLine(x) - h.h
		}
		return r.y+r.dy*t < top
	}
	if below(t0) || below(t1) {
		return true
	}
	if math.Abs(dx) > 1e-9 {
		if t := (h.x + 3.5 - ox) / dx; t > t0 && t < t1 {
			return below(t)
		}
	}
	return false
}

// balconyBlocks treats the projecting balcony slab and its outer railing as
// real sun occluders. Coordinates are transformed into the house's local side
// axis so the same test works for houses on either side of the street.
func (h house) balconyBlocks(r ray) bool {
	if h.seed%3 == 0 || h.z0 >= 45 {
		return false
	}
	sd := float64(h.side)
	ox, dx := r.x*sd, r.dx*sd
	za, zb := h.z0+0.38, h.z1-0.38
	if zb <= za {
		return false
	}
	// The slab is a solid thin box, including the part that projects outward.
	t0, t1 := slab(ox, dx, h.x-0.84, h.x+0.03, 0.001, 1e4)
	t0, t1 = slab(r.y, r.dy, 3.16, 3.42, t0, t1)
	t0, t1 = slab(r.z, r.dz, za-0.14, zb+0.14, t0, t1)
	if t0 <= t1 {
		return true
	}
	// Outer rail: its top rail and closely spaced balusters are represented
	// by their narrow bounding volume at the street-facing edge.
	t0, t1 = slab(ox, dx, h.x-0.98, h.x-0.70, 0.001, 1e4)
	t0, t1 = slab(r.y, r.dy, 3.48, 4.34, t0, t1)
	t0, t1 = slab(r.z, r.dz, za-0.10, zb+0.10, t0, t1)
	return t0 <= t1
}

// Outlines of the luminaire in the photo pixels drawLamp is traced from, so
// that its shadow has the very same shape.
var (
	lampHead = []float64{688, 388, 705, 368, 780, 345, 900, 312, 975, 308, 1035, 330, 1075, 355, 1140, 375, 1255, 352, 1315, 350, 1364, 381, 1345, 397, 1150, 447, 1000, 485, 900, 502, 830, 503, 790, 488, 750, 465, 690, 420}
	lampCell = []float64{782, 352, 785, 335, 794, 272, 815, 260, 862, 254, 880, 268, 900, 335, 895, 352}
	lampNeck = []float64{520, 468, 690, 388, 750, 430, 760, 478, 715, 505, 650, 530, 560, 552, 540, 535}
)

// inside reports whether (u, v) lies within the polygon given as u, v pairs.
func inside(poly []float64, u, v float64) bool {
	in := false
	for i, j := 0, len(poly)-2; i < len(poly); j, i = i, i+2 {
		ui, vi, uj, vj := poly[i], poly[i+1], poly[j], poly[j+1]
		if (vi > v) != (vj > v) && u < ui+(uj-ui)*(v-vi)/(vj-vi) {
			in = !in
		}
	}
	return in
}

// onArm reports whether (u, v) lies on the bent tube from the pole to the head,
// the same curve drawLamp strokes.
func onArm(u, v float64) bool {
	const metre = 830 / headLen
	p := [4]v2{{540 - 1.05*metre, 505 + 0.55*metre}, {200, 640}, {380, 540}, {560, 500}}
	prev := p[0]
	for i := 1; i <= 12; i++ {
		t := float64(i) / 12
		m := 1 - t
		a, b, c, d := m*m*m, 3*m*m*t, 3*m*t*t, t*t*t
		q := v2{a*p[0].x + b*p[1].x + c*p[2].x + d*p[3].x, a*p[0].y + b*p[1].y + c*p[2].y + d*p[3].y}
		dx, dy := q.x-prev.x, q.y-prev.y
		k := clamp01(((u-prev.x)*dx + (v-prev.y)*dy) / (dx*dx + dy*dy))
		if math.Hypot(u-prev.x-k*dx, v-prev.y-k*dy) < 36 {
			return true
		}
		prev = q
	}
	return false
}

// poleBlocks reports whether a lamp pole, arm or head stops the ray.
func poleBlocks(l lamp, r ray) bool {
	px := l.side * poleX
	// Closest approach on the ground, never behind the start, so that the
	// shadow begins right at the foot of the pole.
	t := math.Max(0, (px-r.x)*r.dx+(l.z-r.z)*r.dz)
	if math.Hypot(r.x+r.dx*t-px, r.z+r.dz*t-l.z) < 0.14 && r.y+r.dy*t < poleHeight-0.2 {
		return true
	}
	if math.Abs(r.dz) < 1e-6 {
		return false
	}
	// With a low sun the head comes out flattened, ending in a long point.
	t = clamp01((math.Atan(r.dy)*180/math.Pi - 4) / 24)
	low := 1 - t*t*(3-2*t)
	tip := []float64{1240, 368, 1364 + 700*low, 420, 1150, 470}
	// The arm and luminaire face the viewer. A few slices give them depth.
	const metre = 830 / headLen
	for _, depth := range []float64{-0.16, 0, 0.16} {
		t := (l.z + depth - r.z) / r.dz
		if t <= 0.02 {
			continue
		}
		u := 540 + ((r.x+r.dx*t-px)*-l.side-1.05)*metre
		v := 505 - (r.y+r.dy*t-poleHeight)*metre
		if u < 0 || u > 2100 || v < 200 || v > 800 {
			continue
		}
		flat := 480 + (v-480)/(1-0.5*low)
		if inside(lampHead, u, flat) || inside(lampCell, u, flat) || inside(lampNeck, u, flat) ||
			(low > 0 && inside(tip, u, flat)) || (depth == 0 && onArm(u, v)) {
			return true
		}
	}
	return false
}

// surfaceAt finds what the camera sees at (sx, sy), in design units: a point on
// the ground, a street facade or a gable end, with its normal.
func surfaceAt(houses []house, sx, sy float64) (p, n v3, ok bool) {
	a, b := (sx-camX)/camF, (camY-sy)/camF // x and height above the eye, per metre of depth
	best := zFar                           // the ground is visible up to here
	if b < 0 {
		if z := camH / -b; z < best {
			best, p, n, ok = z, v3{a * z, 0.02, z}, v3{0, 1, 0}, true
		}
	}
	for _, h := range houses {
		sd := float64(h.side)
		if a*sd > 1e-6 { // street facade
			z := sd * h.x / a
			if y := camH + b*z; z >= h.z0 && z <= h.z1 && z < best && y >= 0 && y <= h.h+0.04 {
				best, p, n, ok = z, v3{sd * (h.x - 0.03), y, z}, v3{-sd, 0, 0}, true
			}
		}
		if z, q, hit := h.roofSurface(a, b); hit && z < best {
			best, p, n, ok = z, q, unit(v3{-sd * h.roof / (3.5 + eaveOut), 1, 0}), true
		}
		x, y := a*h.z0*sd, camH+b*h.z0 // gable end
		if h.z0 < best && x >= h.x && x <= h.x+7 && y >= 0 && y <= h.roofLine(x) {
			best, p, n, ok = h.z0, v3{x * sd, y, h.z0 - 0.03}, v3{0, 0, -1}, true
		}
	}
	if q, m, hit := churchSurface(a, b); hit && q.z < best && sy < camY+camF*camH/zFar {
		best, p, n, ok = q.z, q, m, true
	}
	return p, n, ok
}

// roofSurface finds the roof sheet seen along the camera slopes (a, b). Without
// it the shadow of the wall hidden behind the roof would be painted on top.
func (h house) roofSurface(a, b float64) (z float64, p v3, ok bool) {
	sd := float64(h.side)
	k := h.roof / (3.5 + eaveOut) // rise per metre from the eave to the ridge
	den := b - k*a*sd
	// Walk the same straight pieces drawRoof paints, so the outline matches
	// the corrugation exactly, even when the sheet is seen almost edge-on.
	const step = eavePitch / 8
	// The hit has z*den between these two heights, which leaves only the few
	// pieces worth testing (this runs for every pixel and house).
	lo := h.h + 0.1 - eaveWave - camH - k*(h.x-eaveOut)
	hi := lo + 2*eaveWave
	from, to := h.z0, h.z1
	switch {
	case den > 1e-9:
		from, to = math.Max(from, lo/den), math.Min(to, hi/den)
	case den < -1e-9:
		from, to = math.Max(from, hi/den), math.Min(to, lo/den)
	case lo > 0 || hi < 0:
		return 0, p, false
	}
	if from > to {
		return 0, p, false
	}
	first := h.z0 + step*math.Floor((from-h.z0)/step)
	for z0 := first; z0 < h.z1-1e-6 && z0 <= to; z0 += step {
		z1 := math.Min(h.z1, z0+step)
		e0 := eaveY(h, z0, eaveWave)
		m := (eaveY(h, z1, eaveWave) - e0) / (z1 - z0)
		if math.Abs(den-m) < 1e-9 {
			continue
		}
		z = (e0 - m*z0 - camH - k*(h.x-eaveOut)) / (den - m)
		if ox := a * sd * z; z >= z0 && z <= z1 && ox >= h.x-eaveOut && ox <= h.x+3.5 {
			// Lift the point so the sheet does not shade itself.
			return z, v3{a * z, camH + b*z + 0.12, z}, true // the nearest piece
		}
	}
	return 0, p, false
}

// onRoof reports whether p is a point of this house's own roof sheet.
func (h house) onRoof(p v3) bool {
	ox := p.x * float64(h.side)
	return p.y > h.h+0.1 && p.z >= h.z0 && p.z <= h.z1 && ox >= h.x-eaveOut && ox <= h.x+3.5
}

// chTurn is how far (degrees, clockwise) the church front is turned from facing
// straight down the street. With 13 it catches the sun from about 15:45 in June
// and from noon in December.
const chTurn = 13.0

// turnChurchSun gives the sun direction as the turned church front sees it.
func turnChurchSun(dx, dz float64) (float64, float64) {
	sin, cos := math.Sin(rad(chTurn)), math.Cos(rad(chTurn))
	return dx*cos - dz*sin, dx*sin + dz*cos
}

// blockShadesChurch reports whether the city blocks behind the two rows of
// houses stop a ray from the church front. The rows hide those buildings from the
// camera, but a very low, slanting sun casts their shadow across the cross street.
func blockShadesChurch(r ray) bool {
	const lot, end = 8.0, 78.0 // the blocks end where the visible rows do
	for _, side := range []float64{-1, 1} {
		for i := 0; i < 6; i++ {
			x0 := facadeX + 7 + lot*float64(i)
			height := 5.4 + 2.6*noise(i, int(side)+57)
			if boxBlocks(r, math.Min(side*x0, side*(x0+lot)), math.Max(side*x0, side*(x0+lot)), 0, height, 0, end) {
				return true
			}
		}
	}
	return false
}

// sunRay converts the astronomical azimuth and altitude into the scene's
// world-space direction towards the sun.
func (s *scene) sunRay() (dx, rise, dz float64) {
	// SkyState.Azimuth is measured clockwise from true north. Map it into
	// the scene's horizontal X/Z plane instead of assuming sunrise is always
	// at the left edge of the card. Keep the real elevation from ComputeSky.
	ax := rad(s.sky.Azimuth - cameraAzimuth)
	dx, dz = math.Sin(ax), math.Cos(ax)
	if math.Hypot(dx, dz) < 1e-8 {
		dx, dz = 0, 1
	}
	return dx, math.Tan(rad(math.Max(0.6, math.Min(80, s.sky.Altitude)))), dz
}

// lowSun is 1 with the sun on the horizon and 0 from 28 degrees up.
func (s *scene) lowSun() float64 {
	t := clamp01((s.sky.Altitude - 4) / 24)
	return 1 - t*t*(3-2*t)
}

// brightnessAt says how bright a small object at p looks: full only when the
// sun really reaches it, dim in shade, under cloud and at twilight.
func (s *scene) brightnessAt(p v3) float64 {
	alt := s.sky.Altitude
	daylight := clamp01((alt + 4) / 30)
	if s.cond.precipitating() || (s.overcast && s.cond != condClear) || !s.sky.IsDay {
		return 0.3 + 0.3*daylight
	}
	dx, rise, dz := s.sunRay()
	r := ray{p.x, p.y, p.z, dx, rise, dz}
	for _, h := range s.houses {
		if h.blocks(r, eaveWave) {
			return 0.35 + 0.3*daylight
		}
	}
	return 0.55 + 0.45*clamp01(alt/20)
}

// applySunlight lights whatever the sun reaches and shades the rest, on the
// ground and on the walls, with the outline of the opposite houses and poles.
// At sunrise only the top of the walls catches the sun and everything below is
// one soft shade; the line comes down as the sun climbs, until the light reaches
// the street and the shadows on it become sharp.
func (s *scene) applySunlight(houses []house) {
	alt := s.sky.Altitude
	if !s.sky.IsDay || alt <= -0.5 || s.snowing {
		return
	}
	power := clamp01((alt + 0.5) / 4)
	switch {
	case s.cond.precipitating():
		return
	case s.overcast && s.cond != condClear:
		power *= 0.12
	}
	hx, rise, hz := s.sunRay()
	// At the first light, preserve the angular roof/eave silhouette: the
	// intersecting roof planes produce a long, asymmetric (scalene) shadow.
	// As the sun rises, a little more eave variation and penumbra soften it.
	shadowRise := clamp01((alt + 0.5) / 22)
	shadowRise = shadowRise * shadowRise * (3 - 2*shadowRise)
	// Corrugated fibre-cement sheets leave a gently scalloped shadow edge.
	// Keep the outline crisp and scalene at low sun; let the corrugation and
	// penumbra become rounder gradually as the sun climbs.
	wave := eaveWave * (0.62 + 0.38*shadowRise)

	const res = 4.0 // mask pixels per design unit
	w, h := int(cardW*res), int(math.Ceil(s.height*res))
	// Red marks sunlit surface, green marks shaded surface.
	mask := image.NewNRGBA(image.Rect(0, 0, w, h))
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			p, n, ok := surfaceAt(houses, (float64(px)+0.5)/res, (float64(py)+0.5)/res)
			col := color.NRGBA{0, 0, 0, 255}
			if ok {
				r := ray{p.x, p.y, p.z, hx, rise, hz}
				// The church front is turned a little from the street.
				own := r
				if n.z < 0 && p.z >= churchScale*chTowerZ-0.5 {
					own.dx, own.dz = turnChurchSun(hx, hz)
				}
				lit := n.x*own.dx+n.y*rise+n.z*own.dz > 0
				lit = lit && !churchBlocks(own)
				if lit && n.z < 0 && p.z >= churchScale*chTowerZ-0.5 {
					lit = !blockShadesChurch(r)
				}
				for i := 0; lit && i < len(houses); i++ {
					// A roof sheet is never shaded by its own eave.
					lit = (houses[i].onRoof(p) || !houses[i].blocks(r, wave)) && !houses[i].balconyBlocks(r)
				}
				for i := 0; lit && i < len(lamps); i++ {
					lit = !poleBlocks(lamps[i], r)
				}
				if lit {
					col.R = 255
				} else {
					col.G = 255
				}
			}
			mask.SetNRGBA(px, py, col)
		}
	}
	// Keep the sunrise/sunset silhouette deliberately angular. With the sun
	// climbing, broaden the penumbra progressively so the triangular edge
	// transitions into a rounded, soft shadow.
	softness := clamp01((alt - 1.0) / 20.0)
	softness = softness * softness * (3 - 2*softness)
	blurRadius := res * (0.012 + 0.34*softness)
	soft := imaging.Blur(mask, blurRadius)
	big := imaging.Resize(soft, s.dc.Width(), int(float64(h)*s.S/res), imaging.Linear)

	tint, _ := sunlightTint(alt)
	img := s.dc.Image().(*image.RGBA)
	b := img.Bounds().Intersect(big.Bounds())
	warm := [3]float64{tint.r, tint.g, tint.b}
	cool := [3]float64{0.50, 0.44, 0.34} // shade keeps some blue sky light
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			i := img.PixOffset(x, y)
			p := img.Pix[i : i+4 : i+4]
			m := big.PixOffset(x, y)
			lit, shade := float64(big.Pix[m])/255*power, float64(big.Pix[m+1])/255*power
			if p[3] == 0 || lit+shade == 0 {
				continue
			}
			for k := 0; k < 3; k++ {
				v := float64(p[k])
				v += lit*(v*0.55*warm[k]+22*warm[k]*warm[k]) - shade*v*cool[k]*0.55
				p[k] = uint8(math.Max(0, math.Min(float64(p[3]), v)))
			}
		}
	}
}

// -------------------------------------------------------------- scene ----

// drawStreet renders the street on its own opaque layer and then composites it,
// so that hidden faces never bleed through when opacityMul < 1.
func (c *card) drawStreet(sky SkyState, cond condKind, opacityMul float64) {
	layer := gg.NewContext(c.dc.Width(), c.dc.Height())
	day := clamp01((sky.Altitude + 6) / 24)
	// Use the astronomical azimuth/elevation for the world-space light vector.
	// The moon keeps its existing screen-space path at night.
	var sun v3
	if sky.IsDay {
		a, e := rad(sky.Azimuth-cameraAzimuth), rad(math.Max(0.6, sky.Altitude))
		sun = unit(v3{math.Sin(a) * math.Cos(e), math.Sin(e), math.Cos(a) * math.Cos(e)})
	} else {
		sx, sy := celestialPosition(sky.Frac)
		sun = unit(v3{(sx - camX) / camF, math.Max(0.02, (camY-sy)/camF), 1})
	}

	direct := clamp01((sky.Altitude + 1) / 9)
	fogMul := 0.75
	switch cond {
	case condCloudy:
		direct *= 0.1
	case condRain, condStorm, condSnow:
		direct, fogMul = 0, 0.95
	case condFog:
		direct, fogMul = 0, 1.6
	}
	pal := skyPalette(sky, cond)
	h := mixRGB(pal.top, pal.bottom, 0.6)

	s := &scene{
		dc: layer, lights: gg.NewContext(c.dc.Width(), c.dc.Height()), rain: c.rain, S: c.S, sky: sky, day: day,
		night:   clamp01((3 - sky.Altitude) / 10),
		sun:     sun,
		direct:  direct,
		haze:    color.NRGBA{uint8(h.r * 255), uint8(h.g * 255), uint8(h.b * 255), 255},
		fogMul:  fogMul,
		wet:     cond == condRain || cond == condStorm,
		snowing: cond == condSnow,
		snow:    c.snow,

		overcast: cond != condClear || c.cover >= 1,
		cond:     cond,
		height:   c.H,
	}

	houses := buildHouses()
	s.houses = houses
	s.drawHills()
	s.drawSkyline()
	s.drawGround(c.H)
	s.drawRainfall()
	if !sky.IsDay {
		s.drawShadows(houses, c.H) // moonlight only
	}
	s.drawRunningWater()
	s.drawLightPools()
	for _, hs := range houses {
		s.drawHouse(hs)
		s.drawRoofWater(hs) // nearer houses still cover it
	}
	s.applySunlight(houses)
	// Street lamps also illuminate the street-facing walls, not just the road.
	streetLayer := s.dc
	facadeGlow := gg.NewContext(c.dc.Width(), c.dc.Height())
	s.dc = facadeGlow
	s.drawFacadeLampLight(houses)
	s.dc = streetLayer
	// A tiny Gaussian blur softens only the edge of the wall illumination.
	// Keeping it on a separate layer avoids blurring the pole, wires or scene.
	blurredFacadeGlow := blurLightLayer(facadeGlow.Image().(*image.RGBA))
	draw.Draw(s.lights.Image().(*image.RGBA), blurredFacadeGlow.Bounds(), blurredFacadeGlow, image.Point{}, draw.Over)
	// Grain and dimming apply to houses and road only.
	level := streetLevelDay + (streetLevelNight-streetLevelDay)*s.night
	level *= 0.55 + 0.45*clamp01(opacityMul)
	img := layer.Image().(*image.RGBA)
	finishLayer(img, level)

	lampLayer := gg.NewContext(c.dc.Width(), c.dc.Height())
	s.dc = lampLayer
	s.drawWires()
	for i := len(lamps) - 1; i >= 0; i-- {
		s.drawLamp(lamps[i])
	}

	dst := c.dc.Image().(*image.RGBA)
	draw.Draw(dst, dst.Bounds(), img, image.Point{}, draw.Over)
	draw.Draw(dst, dst.Bounds(), lampLayer.Image(), image.Point{}, draw.Over)
	draw.Draw(dst, dst.Bounds(), s.lights.Image(), image.Point{}, draw.Over)
	if s.snowing {
		s.dc = c.dc
		s.drawSnowfall()
	}
}

// blurLightLayer applies a subtle 5-tap Gaussian blur to a transparent light
// overlay. The small radius (two pixels) keeps the lighting soft without
// washing out wall details or spreading light across the whole scene.
func blurLightLayer(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	bounds := src.Bounds()
	tmp := image.NewRGBA(bounds)
	dst := image.NewRGBA(bounds)
	weights := [...]int{1, 4, 6, 4, 1}
	const divisor = 16

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			var sum [4]int
			for k, w := range weights {
				xx := x + k - 2
				if xx < bounds.Min.X {
					xx = bounds.Min.X
				} else if xx >= bounds.Max.X {
					xx = bounds.Max.X - 1
				}
				i := src.PixOffset(xx, y)
				for c := 0; c < 4; c++ {
					sum[c] += int(src.Pix[i+c]) * w
				}
			}
			i := tmp.PixOffset(x, y)
			for c := 0; c < 4; c++ {
				tmp.Pix[i+c] = uint8(sum[c] / divisor)
			}
		}
	}

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			var sum [4]int
			for k, w := range weights {
				yy := y + k - 2
				if yy < bounds.Min.Y {
					yy = bounds.Min.Y
				} else if yy >= bounds.Max.Y {
					yy = bounds.Max.Y - 1
				}
				i := tmp.PixOffset(x, yy)
				for c := 0; c < 4; c++ {
					sum[c] += int(tmp.Pix[i+c]) * w
				}
			}
			i := dst.PixOffset(x, y)
			for c := 0; c < 4; c++ {
				dst.Pix[i+c] = uint8(sum[c] / divisor)
			}
		}
	}
	return dst
}

// finishLayer adds a fine plaster/stone grain, softens the saturation a little
// and scales the brightness. Alpha is left alone.
func finishLayer(img *image.RGBA, level float64) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			i := img.PixOffset(x, y)
			p := img.Pix[i : i+4 : i+4]
			if p[3] == 0 {
				continue
			}
			h := uint32(x/3)*73856093 ^ uint32(y/3)*19349663
			h ^= h >> 13
			h *= 1274126177
			grain := 1 + (float64(h>>24)/255-0.5)*0.11
			lum := 0.3*float64(p[0]) + 0.59*float64(p[1]) + 0.11*float64(p[2])
			for k := 0; k < 3; k++ {
				v := (float64(p[k])*0.9 + lum*0.1) * grain * level
				p[k] = uint8(math.Max(0, math.Min(float64(p[3]), v)))
			}
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// drawSnowfall draws layered flakes in screen space. Larger, faster flakes in
// the foreground and smaller, denser flakes near the horizon create depth.
func (s *scene) drawSnowfall() {
	intensity := s.snow
	if intensity < snowLight {
		intensity = snowLight
	}
	count := []int{0, 115, 220, 390}[intensity]
	for i := 0; i < count; i++ {
		layer := noise(i, 91)
		x := 8 + noise(i, 92)*584
		y := noise(i, 93) * s.height
		size := 0.35 + 1.25*layer
		alpha := uint8(85 + 145*layer)
		col := color.NRGBA{238, 245, 252, alpha}
		// A slight diagonal streak suggests falling motion without animation.
		if layer > 0.55 {
			s.line(col, 0.55+size*0.28, v2{x, y}, v2{x + 1.0 + 2.0*layer, y + 2.0 + 4.0*layer})
		} else {
			s.dc.SetColor(col)
			s.dc.DrawCircle(x*s.S, y*s.S, size*s.S)
			s.dc.Fill()
		}
	}
}

// drawRainfall places perspective rain streaks from the skyline (at or just
// beyond the church) towards the viewer. Foreground buildings are drawn later
// and naturally occlude the drops behind them.
func (s *scene) drawRainfall() {
	if s.rain == rainNone {
		return
	}
	counts := []int{0, 190, 390, 720}
	count := counts[s.rain]
	startY := 106.0
	wind := -1.8 - 1.1*float64(s.rain)
	for i := 0; i < count; i++ {
		depth := noise(i, 301)
		x := 3 + noise(i, 302)*594
		y := startY + noise(i, 303)*math.Max(1, s.height-startY)
		length := 1.8 + 4.8*depth
		width := 0.35 + 0.42*depth
		alpha := uint8(55 + 115*depth)
		if s.rain == rainStorm {
			length *= 1.35
			width *= 1.25
			alpha = uint8(math.Min(220, float64(alpha)+25))
		}
		col := color.NRGBA{190, 211, 229, alpha}
		s.line(col, width, v2{x, y}, v2{x + wind*depth, y + length})
	}
}

// --------------------------------------------------------------- rain ----

const (
	rainNone = iota
	rainLight
	rainModerate
	rainStorm
)

const (
	snowNone = iota
	snowLight
	snowModerate
	snowHeavy
)

// snowLevel distinguishes light snow from the heavy-snow weather.com codes.
func snowLevel(code int) int {
	switch code {
	case 41, 43:
		return snowHeavy
	case 15, 16, 42, 46:
		return snowModerate
	case 5, 6, 7, 8, 10, 13, 14, 25:
		return snowLight
	default:
		return snowNone
	}
}

// rainLevel reads how hard it is raining from the weather.com icon code.
func rainLevel(code int) int {
	switch {
	case code == 40 || classifyIcon(code) == condStorm:
		return rainStorm
	case code == 9 || code == 11 || code == 39 || code == 45:
		return rainLight
	case classifyIcon(code) == condRain:
		return rainModerate
	}
	return rainNone
}

// drawRunningWater draws the rain water on the road: thin trickles along the
// gutters in light and moderate rain, a flooded street with torrents in a storm.
func (s *scene) drawRunningWater() {
	if s.rain == rainNone {
		return
	}
	water := mixLamp(s.haze, color.NRGBA{176, 204, 228, 255}, 0.3+0.35*s.day)
	foam := mixLamp(water, color.NRGBA{255, 255, 255, 255}, 0.6)
	if s.rain == rainStorm {
		s.drawFlood(water, foam)
		return
	}
	gutter := []float64{0, 0.45, 0.85}[s.rain]
	lines := []int{0, 3, 7}[s.rain]
	const near, far = 9.0, 70.0

	for _, sd := range []float64{-1, 1} {
		body := water
		body.A = 205
		s.ribbon(sd*(5.3-gutter/2), gutter, near, far, sd*2, 0.09, body)
	}
	// Streaks of reflected light that show the direction of the flow.
	for i := 0; i < lines; i++ {
		sd := float64(i%2*2 - 1)
		col := foam
		col.A = uint8(70 + 100*noise(i, 72))
		s.ribbon(sd*(5.1-noise(i, 71)*gutter), 0.08+0.22*noise(i, 73), near, far, float64(i)*1.7, 0.09, col)
	}
	// Splashes and foam.
	for i := 0; i < []int{0, 30, 90}[s.rain]; i++ {
		z := near + 36*noise(i, 81)*noise(i, 82)
		x := -5.2 + 10.4*noise(i, 83)
		if math.Abs(x) < 3 {
			continue
		}
		col := foam
		col.A = 190
		p := project(v3{x, 0.05, z})
		s.dc.SetColor(col)
		s.dc.DrawEllipse(p.x*s.S, p.y*s.S, camF*0.11/z*s.S, camF*0.03/z*s.S)
		s.dc.Fill()
	}
}

// ribbon is a meandering band of water with ragged edges, running towards the
// viewer from far to near.
func (s *scene) ribbon(x, width, near, far, phase, sway float64, col color.NRGBA) {
	var left, right []v3
	for z := near; z <= far; z *= 1.02 {
		mid := x + sway*(math.Sin(z*0.55+phase)+0.5*math.Sin(z*1.43+phase*3))
		l := width / 2 * (0.7 + 0.6*valueNoise(z*1.1, phase*7+3))
		r := width / 2 * (0.7 + 0.6*valueNoise(z*1.1, phase*7+19))
		left = append(left, v3{math.Max(-5.4, mid-l), 0.03, z})
		right = append(right, v3{math.Min(5.4, mid+r), 0.03, z})
	}
	for i := len(right) - 1; i >= 0; i-- {
		left = append(left, right[i])
	}
	s.poly(col, left...)
}

// drawFlood covers the road in storm water: a sheet that mirrors the sky, two
// fast torrents by the curbs, braided streams crossing the middle, wave
// crests, foam and the rings of the drops.
func (s *scene) drawFlood(water, foam color.NRGBA) {
	const near, far = 8.0, 90.0
	alpha := func(c color.NRGBA, a float64) color.NRGBA {
		c.A = uint8(math.Max(0, math.Min(255, a)))
		return c
	}
	body := mixLamp(water, color.NRGBA{214, 232, 246, 255}, 0.25*s.day)
	deep := mixLamp(water, color.NRGBA{18, 24, 34, 255}, 0.55)

	// Sheet of water: nearly see-through up close, mirror-like far away.
	for z := near; z < far; z *= 1.09 {
		t := clamp01((z - near) / 45)
		s.poly(alpha(mixLamp(deep, water, t), 118+110*t),
			v3{-5.4, 0.02, z}, v3{-5.4, 0.02, z * 1.09}, v3{5.4, 0.02, z * 1.09}, v3{5.4, 0.02, z})
	}
	// Braided streams feeding the gutters.
	for i := 0; i < 7; i++ {
		x := -3.4 + 6.8*(float64(i)+0.5*noise(i, 61))/7
		s.ribbon(x, 0.35+0.7*noise(i, 62), near, far, float64(i)*2.3, 0.45, alpha(body, 55+45*noise(i, 63)))
		s.ribbon(x+0.18, 0.08+0.1*noise(i, 64), near, far, float64(i)*2.3, 0.45, alpha(foam, 45))
	}
	// Torrents: dark trough, bright body and churning foam inside.
	for _, sd := range []float64{-1, 1} {
		s.ribbon(sd*3.9, 3.0, near, far, sd*2, 0.22, alpha(deep, 150))
		s.ribbon(sd*4.2, 2.2, near, far, sd*3, 0.2, alpha(body, 150))
		for i := 0; i < 6; i++ {
			k := i*2 + int(sd) + 2
			s.ribbon(sd*(3.1+2.1*noise(k, 71)), 0.04+0.14*noise(k, 72), near, far, float64(k)*1.7, 0.2, alpha(foam, 40+70*noise(k, 73)))
		}
		// Water piling up against the curb.
		s.ribbon(sd*5.25, 0.45, near, far, sd*9, 0.07, alpha(foam, 150))
	}
	// Wave crests: short rounded arcs bulging downstream, each with a dark trough
	// behind and flecks of foam breaking off the front.
	for i := 0; i < 90; i++ {
		z := near + 40*noise(i, 31)*(0.35+0.65*noise(i, 32))
		x := -4.9 + 9.8*noise(i, 33)
		w, force := 0.18+0.3*noise(i, 34), 0.5
		if i%3 != 0 { // most of them ride the torrents
			x = (3.0 + 2.0*noise(i, 35)) * float64(i%2*2-1)
			force = 1
		}
		var prev v3
		for k := 0; k <= 8; k++ {
			a := math.Pi * float64(k) / 8
			p := v3{x - w*math.Cos(a), 0.06, z - 0.55*w*math.Sin(a)*(0.8+0.4*noise(i, k))}
			if k > 0 {
				edge := math.Sin(math.Pi * (float64(k) - 0.5) / 8) // fades at the tips
				s.line3(alpha(deep, 130*force*edge), 0.1, v3{prev.x, prev.y, prev.z + 0.17}, v3{p.x, p.y, p.z + 0.17})
				s.line3(alpha(foam, (90+120*noise(i, 36))*force*edge), 0.08, prev, p)
			}
			prev = p
		}
		for k := 0; k < 5; k++ {
			f := project(v3{x + w*(noise(i, 41+k)-0.5)*1.6, 0.07, z - 0.55*w - 0.5*noise(i, 51+k)})
			r := camF * (0.02 + 0.035*noise(i, 46+k)) / z
			s.dc.SetColor(alpha(foam, 200*force))
			s.dc.DrawEllipse(f.x*s.S, f.y*s.S, r*s.S, r*0.55*s.S)
			s.dc.Fill()
		}
	}
	// Rings and splashes where the drops hit.
	for i := 0; i < 210; i++ {
		z := near + 34*noise(i, 81)*noise(i, 82)
		p := project(v3{-5.3 + 10.6*noise(i, 83), 0.05, z})
		r := 0.08 + 0.22*noise(i, 84)
		s.dc.SetColor(alpha(foam, 80+90*noise(i, 85)))
		s.dc.SetLineWidth(0.4 * s.S)
		s.dc.DrawEllipse(p.x*s.S, p.y*s.S, camF*r/z*s.S, camF*r*0.28/z*s.S)
		s.dc.Stroke()
		if i%4 == 0 {
			s.line(alpha(foam, 190), 0.6, p, v2{p.x, p.y - camF*0.22/z})
		}
	}
}

// drawGlassDrops puts drops of water on the "window" the street is seen
// through. Each drop works as a small lens: it shows the scene behind it upside
// down, with a dark rim and a bright reflection.
func (c *card) drawGlassDrops() {
	if c.rain == rainNone {
		return
	}
	dst := c.dc.Image().(*image.RGBA)
	src := image.NewRGBA(dst.Bounds())
	copy(src.Pix, dst.Pix)

	count := []int{0, 60, 110, 210}[c.rain]
	for i := 0; i < count; i++ {
		// Many tiny drops and only a few large ones.
		r := c.s(1.1 + 4.6*math.Pow(noise(i, 93), 3))
		c.drop(dst, src, c.s(c.W*noise(i, 91)), c.s(c.H*noise(i, 92)), r, r*(1.05+0.3*noise(i, 94)))
	}
	// Drops that ran down the glass, leaving a trail of droplets behind.
	for i := 0; i < []int{0, 3, 7, 18}[c.rain]; i++ {
		x, y := c.W*noise(i, 95), c.H*(0.15+0.75*noise(i, 96))
		length := 18 + 45*noise(i, 97)
		for k := 0; k < 9; k++ {
			t := float64(k) / 9
			r := c.s(0.5 + 1.2*t)
			wobble := 1.3 * math.Sin(t*7+float64(i))
			c.drop(dst, src, c.s(x+wobble), c.s(y-length*(1-t)), r, r*1.5)
		}
		c.drop(dst, src, c.s(x+1.3*math.Sin(7+float64(i))), c.s(y+2), c.s(3.2), c.s(4.6))
	}
}

func (c *card) drop(dst, src *image.RGBA, cx, cy, rx, ry float64) {
	b := dst.Bounds()
	for y := int(cy - ry - 1); y <= int(cy+ry+1); y++ {
		for x := int(cx - rx - 1); x <= int(cx+rx+1); x++ {
			if !(image.Point{x, y}).In(b) {
				continue
			}
			nx, ny := (float64(x)-cx)/rx, (float64(y)-cy)/ry
			d := math.Hypot(nx, ny)
			cover := clamp01((1 - d) * math.Min(rx, ry))
			if cover <= 0 {
				continue
			}
			// Refraction: sample from the opposite side of the drop.
			sx := int(math.Max(0, math.Min(float64(b.Max.X-1), cx-nx*rx*1.8)))
			sy := int(math.Max(0, math.Min(float64(b.Max.Y-1), cy-ny*ry*1.8)))
			in := src.RGBAAt(sx, sy)
			rim := 1 - 0.55*math.Pow(d, 4)
			// Light gathers at the bottom of the drop.
			glow := 52 * clamp01(ny) * (1 - d*d*0.6)
			spark := 190 * clamp01(1-math.Hypot(nx+0.35, ny+0.45)/0.26)
			old := dst.RGBAAt(x, y)
			mix := func(o, n uint8) uint8 {
				v := math.Min(255, float64(n)*rim*1.08+glow+spark+5)
				return uint8(float64(o)*(1-cover) + v*cover)
			}
			dst.SetRGBA(x, y, color.RGBA{mix(old.R, in.R), mix(old.G, in.G), mix(old.B, in.B), 255})
		}
	}
}

// ------------------------------------------------------------- warning ----

// drawWarningIcon draws the white rounded triangle with a cut-out "!".
func (c *card) drawWarningIcon(x, y float64) {
	// Geometry from the design: bbox (36,195)-(54.6,212).
	const ox, oy, lw, lh = 34.0, 193.0, 24.0, 22.0
	size := func(v float64) int { return int(math.Ceil(c.s(v))) }
	tri := gg.NewContext(size(lw), size(lh))
	tri.SetRGBA(1, 1, 1, 1)
	tri.SetLineWidth(c.s(2.8))
	tri.SetLineJoin(gg.LineJoinRound)
	tri.MoveTo(c.s(45.3-ox), c.s(196.6-oy))
	tri.LineTo(c.s(37.3-ox), c.s(210.7-oy))
	tri.LineTo(c.s(53.3-ox), c.s(210.7-oy))
	tri.ClosePath()
	tri.FillPreserve()
	tri.Stroke()

	hole := gg.NewContext(size(lw), size(lh))
	hole.SetRGBA(0, 0, 0, 1)
	hole.DrawRoundedRectangle(c.s(44.56-ox), c.s(201.29-oy), c.s(1.66), c.s(4.74), c.s(0.83))
	hole.Fill()
	hole.DrawCircle(c.s(45.39-ox), c.s(207.49-oy), c.s(0.86))
	hole.Fill()
	subtractMask(tri, hole)

	c.dc.DrawImage(tri.Image(), int(math.Round(c.s(ox+(x-36)))), int(math.Round(c.s(oy+(y-195)))))
}

// -------------------------------------------------------------- strings ----

// tr reads a card string from the bot's i18n JSON ("weather.card.<key>").
func tr(l func(string) string, key string) string {
	return l("weather.card." + key)
}

type unitSet struct{ temp, speed, precip string }

func unitsFor(l func(string) string) unitSet {
	switch strings.ToLower(l("weather.units")) {
	case "e":
		return unitSet{"°F", "mph", "in"}
	case "h":
		return unitSet{"°C", "mph", "mm"}
	}
	return unitSet{"°C", "km/h", "mm"}
}

func capitalizeFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// shortDayName turns "sexta-feira" into "Sexta".
func shortDayName(dow string) string {
	if i := strings.IndexAny(dow, "-"); i > 0 {
		dow = dow[:i]
	}
	return capitalizeFirst(strings.TrimSpace(dow))
}

// splitLocation gives the card title (city) and the subtitle region text.
func splitLocation(li *WeatherLocationInfo) (title, region string) {
	parts := []string{}
	for _, p := range strings.Split(li.LocationName, ",") {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return li.LocationName, ""
	}
	title = parts[0]
	if len(parts) > 1 {
		region = strings.Join(parts[1:], ", ")
	}
	return title, region
}

func cardNow(options WeatherOptions) time.Time {
	if options.Now.IsZero() {
		return time.Now()
	}
	return options.Now
}

func locationOf(li *WeatherLocationInfo) *time.Location {
	if loc, err := time.LoadLocation(li.Timezone); err == nil {
		return loc
	}
	return time.UTC
}

// ------------------------------------------------------- shared header ----

func (c *card) header(li *WeatherLocationInfo, localNow time.Time, titleMaxW float64) {
	title, region := splitLocation(li)
	size := c.fitSize(title, wBold, 22.7, titleMaxW, 0.6)
	c.text(title, 36.8, 44.1, wBold, size, 0.93, alignLeft)

	sub := localNow.Format("15:04")
	if region != "" {
		sub = region + " | " + sub
	}
	subSize := c.fitSize(sub, wSemiBold, 16.7, titleMaxW, 0.6)
	c.text(sub, 36.7, 61.0, wSemiBold, subSize, 0.45*0.93, alignLeft)
}

func (c *card) panel(x, y, w, h, r float64) {
	c.roundRect(x, y, w, h, r, color.NRGBA{0x00, 0x59, 0xAC, 36})
}

// --------------------------------------------------------- normal card ----

func renderNormalCard(weather *WeatherResponse, l func(string) string, options WeatherOptions) (string, error) {
	li := weather.LocationInfo
	obs := weather.CurrentWeather.WxObservations
	now := cardNow(options)
	loc := locationOf(li)
	sky := ComputeSky(li.Latitude, li.Longitude, loc, now)
	cond := classifyIcon(obs.IconCode)
	units := unitsFor(l)

	showAlert := options.CivilDefense && CivilDefenseAvailable(l) && li.IsBrazil() && weather.CivilAlert != nil
	h := cardCompactH
	if showAlert {
		h = cardFullH
	}
	c, err := newCard(h)
	if err != nil {
		return "", err
	}

	c.rain = rainLevel(obs.IconCode)
	c.snow = snowLevel(obs.IconCode)
	c.cover = cloudCover(obs.IconCode)
	c.drawSky(sky, cond, 1, obs.Temperature, obs.Humidity)
	c.header(li, now.In(loc), 380)

	// Icon tile (kept vertically centred on the temperature block).
	// Fade its white backing at dusk so it does not compete with the night scene.
	tileDaylight := clamp01((sky.Altitude + 6) / 12)
	tileAlpha := uint8(math.Round(28 + 115*tileDaylight))
	c.roundRect(36, 81, 100, 100, 27, color.NRGBA{255, 255, 255, tileAlpha})
	c.icon(obs.IconCode, 86, 131.6, 62)

	// Temperature and condition.
	c.text(fmt.Sprintf("%d%s", obs.Temperature, units.temp), 153.1, 139.0, wBold, 46, 0.93, alignLeft)
	phrase := obs.WXPhraseLong
	psize := c.fitSize(phrase, wMedium, 21.3, 274, 0.4)
	c.text(phrase, 152.4, 160.0, wMedium, psize, 0.93*0.7, alignLeft)

	// Stats block, right aligned.
	rightX := 561.5
	stats := []struct {
		value, label string
		vy, ly       float64
	}{
		{fmt.Sprintf("%d%%", obs.Humidity), tr(l, "humidity"), 93.1, 107.0},
		{fmt.Sprintf("%d %s", obs.WindSpeed, units.speed), tr(l, "wind"), 125.1, 139.0},
		{fmt.Sprintf("%d%s", obs.TemperatureFeelsLike, units.temp), tr(l, "feelslike"), 157.1, 171.0},
	}
	// Secondary information: dimmed so the temperature stays the focus.
	for _, st := range stats {
		c.text(st.value, rightX, st.vy, wSemiBold, 18, 0.62, alignRight)
		c.text(st.label, rightX, st.ly, wMedium, 13.2, 0.48, alignRight)
	}

	if showAlert {
		c.drawWarningIcon(36, 195)
		head := tr(l, "civil")
		hs := c.fitSize(head, wBold, 17.9, 500, 0.6)
		c.text(head, 61.6, 210.2, wBold, hs, 1, alignLeft)
		detail := weather.CivilAlert.Summary
		if detail != "" {
			detail = c.truncate(detail, wBold, 9.9, 524)
			c.text(detail, 36.3, 222.9, wBold, 9.9, 1, alignLeft)
		}
	}
	return c.save()
}

// ------------------------------------------------------ extended card ----

var (
	hourColumnX = []float64{87, 143, 191, 239, 290, 341, 392, 443, 493}
	weekColumnX = []float64{80.4, 125.2, 163.6, 201.2, 242.0, 282.8, 323.6}
)

type hourEntry struct {
	label string
	temp  string
	icon  int
	qpf   float64 // forecast precipitation for that hour, in units.precip
}

func hourlyEntries(weather *WeatherResponse, l func(string) string, now time.Time, units unitSet) []hourEntry {
	obs := weather.CurrentWeather.WxObservations
	out := []hourEntry{{
		label: now.In(locationOf(weather.LocationInfo)).Format("15:04"),
		temp:  fmt.Sprintf("%d°", obs.Temperature),
		icon:  obs.IconCode,
		qpf:   obs.Precip1Hour,
	}}
	if weather.HourlyForecast == nil {
		return out
	}
	for _, h := range weather.HourlyForecast.Forecast {
		if len(out) >= len(hourColumnX) {
			break
		}
		t, err := time.Parse("2006-01-02T15:04:05-0700", h.ValidLocal)
		if err != nil || !t.After(now) || h.Temp == nil {
			continue
		}
		code := 44
		switch {
		case h.IconCD != nil:
			code = *h.IconCD
		case h.IconCode != nil:
			code = *h.IconCode
		}
		qpf := 0.0
		if h.QPF != nil {
			qpf = *h.QPF
		}
		out = append(out, hourEntry{
			label: fmt.Sprintf("%02d", t.Hour()),
			temp:  fmt.Sprintf("%d°", *h.Temp),
			icon:  code,
			qpf:   qpf,
		})
	}
	return out
}

// dailyRainTotal returns today's forecast total precipitation (the daily
// forecast's own QPF, already in units.precip), or false when unavailable.
func dailyRainTotal(weather *WeatherResponse) (float64, bool) {
	if weather.DailyForecast == nil || len(weather.DailyForecast.Forecast) == 0 {
		return 0, false
	}
	q := weather.DailyForecast.Forecast[0].QPF
	if q == nil {
		return 0, false
	}
	return *q, true
}

// drawRainChart draws a small bar chart of hours' precipitation (one bar per
// hourColumnX column, aligned under the hourly panel above it) plus today's
// forecast total, inside the panel at (x, y, w, h).
func (c *card) drawRainChart(x, y, w, h float64, hours []hourEntry, total float64, haveTotal bool, units unitSet, l func(string) string) {
	title := strings.ToUpper(fmt.Sprintf(tr(l, "rain_chart"), units.precip))
	c.text(title, x+16, y+13.5, wBold, 9.5, 0.76, alignLeft)
	if haveTotal {
		label := fmt.Sprintf(tr(l, "rain_today"), total, units.precip)
		c.text(label, x+w-16, y+13.5, wSemiBold, 9.5, 0.76, alignRight)
	}

	maxQPF := 0.0
	for _, hr := range hours {
		if hr.qpf > maxQPF {
			maxQPF = hr.qpf
		}
	}

	const (
		barW    = 14.0
		barMaxH = 11.0
	)
	base := y + h - 18.0
	for i, hr := range hours {
		if i >= len(hourColumnX) {
			break
		}
		cx := hourColumnX[i]
		bh := 2.0
		alpha := uint8(60)
		if maxQPF > 0 && hr.qpf > 0 {
			bh = math.Max(2.0, barMaxH*hr.qpf/maxQPF)
			alpha = 217
		}
		c.roundRect(cx-barW/2, base-bh, barW, bh, 3, color.NRGBA{79, 168, 255, alpha})
		// Keep the chart aligned with the hourly forecast above it. The first
		// bar is the current observation; subsequent bars represent forecast
		// hours, so show their local time and amount directly under each bar.
		label := fmt.Sprintf("%.1f%s", hr.qpf, units.precip)
		c.text(label, cx, base+7, wMedium, 7.2, 0.76, alignCenter)
		c.text(hr.label, cx, base+15, wRegular, 6.8, 0.62, alignCenter)
	}
}

func renderExtendedCard(weather *WeatherResponse, l func(string) string, options WeatherOptions) (string, error) {
	weather.ensureHourly(l)

	li := weather.LocationInfo
	obs := weather.CurrentWeather.WxObservations
	now := cardNow(options)
	loc := locationOf(li)
	sky := ComputeSky(li.Latitude, li.Longitude, loc, now)
	cond := classifyIcon(obs.IconCode)
	units := unitsFor(l)

	c, err := newCard(cardExtendedH)
	if err != nil {
		return "", err
	}
	c.rain = rainLevel(obs.IconCode)
	c.snow = snowLevel(obs.IconCode)
	c.cover = cloudCover(obs.IconCode)
	c.drawSky(sky, cond, 0.77, obs.Temperature, obs.Humidity)

	c.panel(36, 75, 512, 103, 15)
	c.panel(36, 184, 328, 49, 12)
	c.panel(375, 184, 173, 49, 12)
	c.panel(36, 241, 512, 47, 12)

	c.header(li, now.In(loc), 285)

	// Top right: title + bot name.
	c.text(tr(l, "extended"), 547.0, 44.1, wBold, 22.7, 0.93, alignRight)
	if options.BotName != "" {
		name := c.truncate(options.BotName, wSemiBold, 17.2, 200)
		c.text(name, 547.4, 61.0, wSemiBold, 17.2, 0.93, alignRight)
	}

	// Hourly panel.
	c.text(tr(l, "today_title"), 62.4, 97.9, wBold, 14, 0.88, alignLeft)
	c.text(fmt.Sprintf(tr(l, "temp_label"), units.temp), 62.3, 108.8, wMedium, 10, 0.88, alignLeft)

	hours := hourlyEntries(weather, l, now, units)
	for i, h := range hours {
		cx := hourColumnX[i]
		weight := wBold
		lsize := 10.5
		if i == 0 {
			weight, lsize = wRegular, 10.2
		}
		c.text(h.label, cx, 126.1, weight, lsize, 0.76, alignCenter)
		c.icon(h.icon, cx, 129.865+19.5/2, 19.5)
		c.text(h.temp, cx, 160.2, wBold, 11, 0.76, alignCenter)
	}

	// Rain chart panel (below the hourly/weekly panels).
	total, haveTotal := dailyRainTotal(weather)
	c.drawRainChart(36, 241, 512, 47, hours, total, haveTotal, units, l)

	// Weekly strip.
	period := "day"
	if !sky.IsDay {
		period = "night"
	}
	var days []WeatherDailyForecastInfo
	if weather.DailyForecast != nil {
		days = weather.DailyForecast.Forecast
	}
	if len(days) > len(weekColumnX) {
		days = days[:len(weekColumnX)]
	}
	for i, d := range days {
		cx := weekColumnX[i]
		code := 44
		if p := d.GetForecastPeriod(period); p != nil {
			code = p.IconCode
		}
		if i == 0 {
			c.text(strings.ToUpper(tr(l, "today")), cx, 197.1, wRegular, 8.3, 0.76, alignCenter)
			c.icon(obs.IconCode, cx, 200.9+7.8, 15.6)
			c.text(fmt.Sprintf("%d°", obs.Temperature), cx, 224.3, wBold, 9.0, 0.76, alignCenter)
			continue
		}
		c.text(strings.ToUpper(utils.FirstRunes(d.Date, 3)), cx, 197.1, wBold, 8.4, 0.76, alignCenter)
		c.icon(code, cx, 200.9+7.8, 15.6)
		rng := "--"
		if d.TemperatureMin != nil && d.TemperatureMax != nil {
			rng = fmt.Sprintf("%d-%d°", *d.TemperatureMin, *d.TemperatureMax)
		}
		c.text(rng, cx, 224.3, wBold, 7.9, 0.76, alignCenter)
	}

	// Hottest / coldest day.
	hot, cold := -1, -1
	for i, d := range days {
		if d.TemperatureMax != nil && (hot < 0 || *d.TemperatureMax > *days[hot].TemperatureMax) {
			hot = i
		}
		if d.TemperatureMin != nil && (cold < 0 || *d.TemperatureMin < *days[cold].TemperatureMin) {
			cold = i
		}
	}
	dayName := func(i int) string {
		if i == 0 {
			return tr(l, "today")
		}
		return shortDayName(days[i].Date)
	}
	minmax := func(i int) string {
		d := days[i]
		lo, hi := 0, 0
		if d.TemperatureMin != nil {
			lo = *d.TemperatureMin
		}
		if d.TemperatureMax != nil {
			hi = *d.TemperatureMax
		}
		return fmt.Sprintf(tr(l, "minmax"), lo, hi)
	}
	const boxW = 160.0
	if hot >= 0 {
		t := c.truncate(fmt.Sprintf(tr(l, "hottest"), dayName(hot)), wBold, 7.6, boxW)
		c.text(t, 386.2, 199.8, wBold, 7.6, 1, alignLeft)
		c.text(c.truncate(minmax(hot), wMedium, 6.7, boxW), 386.3, 206.5, wMedium, 6.7, 0.56, alignLeft)
	}
	if cold >= 0 {
		t := c.truncate(fmt.Sprintf(tr(l, "coldest"), dayName(cold)), wBold, 7.6, boxW)
		c.text(t, 386.2, 215.8, wBold, 7.6, 1, alignLeft)
		c.text(c.truncate(minmax(cold), wMedium, 6.7, boxW), 386.3, 222.5, wMedium, 6.7, 0.56, alignLeft)
	}
	return c.save()
}

// ------------------------------------------------------------- output ----

func (c *card) save() (string, error) {
	if c.err != nil {
		return "", c.err
	}
	dir := fmt.Sprintf("%s/%s", config.DownloadPath, "weather")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	filename := filepath.Join(dir, fmt.Sprintf("weather_%s.png", uuid.NewString()))
	if err := c.dc.SavePNG(filename); err != nil {
		return "", err
	}
	return filepath.Abs(filename)
}

// makeWeatherRedesign renders the Figma card: the normal card, or the extended
// one when options.Extended is set.
func makeWeatherRedesign(weather *WeatherResponse, l func(string) string, options WeatherOptions) (string, error) {
	if weather == nil || weather.LocationInfo == nil || weather.CurrentWeather == nil {
		return "", fmt.Errorf("incomplete weather data")
	}
	if options.Extended {
		return renderExtendedCard(weather, l, options)
	}
	return renderNormalCard(weather, l, options)
}

// RenderWeatherToken draws a new card for a button token in the requested
// layout, at the current time, and remembers that layout for the next tap.
func RenderWeatherToken(token string, extended bool, l func(string) string) (string, error) {
	resp, options, ok := GetCachedWeather(token)
	if !ok {
		return "", fmt.Errorf("weather card expired")
	}
	options.Extended = extended
	// Never reuse the first render's clock: sun, shadows and lamps follow now.
	options.Now = time.Time{}
	path, err := MakeWeatherInterface(resp, l, options)
	if err != nil {
		return "", err
	}
	updateCachedWeatherOptions(token, options)
	return path, nil
}

// ToggleWeatherToken is the handler for the Extender/Voltar button: it flips
// between the normal and the extended card. The returned file must EDIT the
// original message's image (editMessageMedia or equivalent), not send a new
// message. extended is the new state: when true the button must now read
// "Voltar" (WeatherToggleLabel(l, true)), otherwise "Extender".
func ToggleWeatherToken(token string, l func(string) string) (path string, extended bool, err error) {
	_, options, ok := GetCachedWeather(token)
	if !ok {
		return "", false, fmt.Errorf("weather card expired")
	}
	extended = !options.Extended
	path, err = RenderWeatherToken(token, extended, l)
	return path, extended, err
}

// ExtendWeatherToken always renders the extended card.
func ExtendWeatherToken(token string, l func(string) string) (path string, options WeatherOptions, err error) {
	path, err = RenderWeatherToken(token, true, l)
	_, options, _ = GetCachedWeather(token)
	return path, options, err
}

// WeatherToggleLabel is the text of the toggle button for the given state.
// Override with weather.card.extend / weather.card.back in the locale files.
func WeatherToggleLabel(l func(string) string, extended bool) string {
	if extended {
		return tr(l, "back")
	}
	return tr(l, "extend")
}

// ------------------------------------------------------------- sun disc ----

// sunDiscPosition is where the sun is drawn. X keeps following the real solar
// azimuth through the same pinhole camera used by the street, so the sun rises,
// crosses the sky and disappears behind the camera when its azimuth falls out of
// the view — the same behaviour as before. Only the vertical mapping changed:
// Y now tracks the real solar altitude without the exponential easing that used
// to crush every high sun into a thin strip near the top edge. The sun sits on
// the street horizon at altitude ~0 and climbs toward the top of the card as it
// approaches zenith, so it actually moves up and down through the day.
func sunDiscPosition(sky SkyState) (x, y float64, visible bool) {
	az := rad(sky.Azimuth - cameraAzimuth)
	forward := math.Cos(az)
	if sky.Altitude < -0.833 || forward <= 0.015 {
		return 0, 0, false
	}
	x = camX + camF * math.Sin(az) / forward
	// Altitude do sol mapeada para a altura na carta: no horizonte (alt ~ 0) o
	// sol fica na linha do horizonte da rua (camY); no zênite (alt = 90) fica
	// perto do topo. Sem o esmagamento exponencial de antes, o sol sobe e desce
	// visivelmente ao longo do dia.
	y = camY - (sky.Altitude/90.0)*(camY-40)
	y = math.Max(30, math.Min(camY+10, y))
	x = math.Max(20, math.Min(cardW-20, x))
	return x, y, true
}

// -------------------------------------------------------- church volume ----

// Same numbers as drawHorizon/drawChurch: origin (-1, 0, 44), 10.5 x 8.8 x 5.2.
const (
	chX0, chX1 = -6.25, 4.25
	chZ0, chZ1 = 44.0, 52.8
	chWallH    = 5.2
	chRidge    = chWallH + 1.75
	chTowerHW  = 2.05 / 2
	chTowerTop = chWallH + 3.55
	chTowerZ   = chZ0 - 1.40 // far enough out to shade the nave front
	chCapH     = 1.65
	chCapHW    = chTowerHW + 0.2
)

var chTowers = [2]float64{chX0 + 1.18, chX1 - 1.18}

// The church is drawn with its front at chZ0, but the ground covers its foot up
// to the horizon, so on screen it stands at the end of the street. For light and
// shadow it is scaled about the eye by churchScale: the picture is identical and
// the building really is beyond the visible ground.
const churchScale = zFar / chZ0

// churchSurface finds the church front seen along the camera slopes (a, b):
// x = a*z and y = camH + b*z.
func churchSurface(a, b float64) (p, n v3, ok bool) {
	p, n, ok = churchFront(a, b)
	p = v3{p.x * churchScale, camH + (p.y-camH)*churchScale, p.z * churchScale}
	return p, n, ok
}

// churchFront is churchSurface in the coordinates the church is drawn with.
func churchFront(a, b float64) (p, n v3, ok bool) {
	// Towers stand 0.3 m in front of the nave, so test them first.
	x, y := a*chTowerZ, camH+b*chTowerZ
	for _, tx := range chTowers {
		// The side of the tower that faces the middle of the church.
		side, out := tx+chTowerHW, 1.0
		if tx > (chX0+chX1)/2 {
			side, out = tx-chTowerHW, -1.0
		}
		if a*out < -1e-9 {
			z := side / a
			if y := camH + b*z; z >= chTowerZ && z <= chZ0 && y >= 0 && y <= chTowerTop {
				return v3{side + 0.03*out, y, z}, v3{out, 0, 0}, true
			}
		}
		d := math.Abs(x - tx)
		if d <= chTowerHW && y >= 0 && y <= chTowerTop {
			return v3{x, y, chTowerZ - 0.03}, v3{0, 0, -1}, true
		}
		if y > chTowerTop && y <= chTowerTop+chCapH && d <= chCapHW*(1-(y-chTowerTop)/chCapH) {
			return v3{x, y, chTowerZ - 0.03}, unit(v3{0, 0.8, -chCapH}), true
		}
	}
	x, y = a*chZ0, camH+b*chZ0
	half, cx := (chX1-chX0)/2, (chX0+chX1)/2
	d := math.Abs(x - cx)
	if d <= half && y >= 0 && y <= chWallH+(chRidge-chWallH)*(1-d/half) {
		return v3{x, y, chZ0 - 0.03}, v3{0, 0, -1}, true
	}
	return p, n, false
}

func boxBlocks(r ray, x0, x1, y0, y1, z0, z1 float64) bool {
	t0, t1 := slab(r.x, r.dx, x0, x1, 0.02, 1e4)
	t0, t1 = slab(r.y, r.dy, y0, y1, t0, t1)
	t0, t1 = slab(r.z, r.dz, z0, z1, t0, t1)
	return t0 <= t1
}

// churchBlocks reports whether the church stops a ray going towards the sun.
func churchBlocks(r ray) bool {
	// Bring the ray to the drawing coordinates; its direction does not change.
	r.x, r.y, r.z = r.x/churchScale, camH+(r.y-camH)/churchScale, r.z/churchScale
	if boxBlocks(r, chX0, chX1, 0, chWallH, chZ0, chZ1) {
		return true
	}
	// Pitched roof and tower caps as thin stacked slices.
	const steps = 6
	half, cx := (chX1-chX0)/2, (chX0+chX1)/2
	for i := 0; i < steps; i++ {
		lo, hi := float64(i)/steps, float64(i+1)/steps
		w := half * (1 - (lo+hi)/2)
		h := chRidge - chWallH
		if boxBlocks(r, cx-w, cx+w, chWallH+h*lo, chWallH+h*hi, chZ0, chZ1) {
			return true
		}
	}
	for _, tx := range chTowers {
		if boxBlocks(r, tx-chTowerHW, tx+chTowerHW, 0, chTowerTop, chTowerZ, chZ0+1.65) {
			return true
		}
		for i := 0; i < steps; i++ {
			lo, hi := float64(i)/steps, float64(i+1)/steps
			k := 1 - (lo+hi)/2
			if boxBlocks(r, tx-chCapHW*k, tx+chCapHW*k, chTowerTop+chCapH*lo, chTowerTop+chCapH*hi,
				chZ0+0.62-0.8*k, chZ0+0.62+1.2*k) {
				return true
			}
		}
	}
	return false
}

// drawTowerCap draws the four faces of a tower roof, each with its true normal.
// Back first, then sides, then front.
func (s *scene) drawTowerCap(tx float64, tile, tileDark color.NRGBA) {
	f, b := chTowerZ+0.12, chZ0+1.82
	l, r := tx-chCapHW, tx+chCapHW
	apex := v3{tx, chTowerTop + chCapH, chZ0 + 0.62}
	face := func(col color.NRGBA, n, p, q v3) {
		s.poly(s.churchLit(col, unit(n), chZ0), p, q, apex)
	}
	y := chTowerTop
	face(tileDark, v3{0, 1.2, chCapH}, v3{r, y, b}, v3{l, y, b})
	face(tile, v3{-chCapH, chCapHW, 0}, v3{l, y, b}, v3{l, y, f})
	face(tileDark, v3{chCapH, chCapHW, 0}, v3{r, y, f}, v3{r, y, b})
	face(tile, v3{0, 0.8, -chCapH}, v3{l, y, f}, v3{r, y, f})
}

// ------------------------------------------------------------- horizon ----

// drawHills goes first.
func (s *scene) drawHills() {
	hill := mixLamp(s.lit(color.NRGBA{74, 112, 82, 255}, v3{0, 0, -1}, 0), s.haze, 0.45)
	s.poly2(hill, v2{150, 152}, v2{175, 133}, v2{220, 122}, v2{262, 131}, v2{300, 124}, v2{345, 117}, v2{392, 130}, v2{425, 126}, v2{455, 152})
}

// drawSkyline goes BEFORE drawGround, which hides the foot of the buildings and
// keeps them sitting far away, at the end of the street. Farthest first.
func (s *scene) drawSkyline() {
	s.drawCellTower(v3{5.8, 0, 51}, 15.0)
	for i := 0; i < 15; i++ {
		x := -13.0 + float64(i)*1.85
		if x > -4.2 && x < 4.5 {
			continue
		}
		z := 49.0 + 5.0*noise(i, 31)
		h := 3.0 + 2.4*noise(i, 32)
		trunk := s.lit(color.NRGBA{91, 67, 48, 255}, v3{1, 0, 0}, z)
		s.line3(trunk, 0.20, v3{x, 0, z}, v3{x, h * 0.62, z})
		for layer := 0; layer < 3; layer++ {
			y := h * (0.42 + 0.19*float64(layer))
			r := (1.35 - 0.22*float64(layer)) * (0.75 + 0.4*noise(i, layer+41))
			leaf := s.lit(mixLamp(color.NRGBA{43, 91, 53, 255}, color.NRGBA{83, 126, 66, 255}, noise(i, layer+50)), v3{0.1, 0.9, -0.2}, z)
			s.poly(leaf, v3{x - r, y, z}, v3{x, y + r*1.45, z}, v3{x + r, y, z}, v3{x, y - r*0.45, z})
		}
	}
	s.drawChurch(v3{-1.0, 0, 44}, chX1-chX0, chZ1-chZ0, chWallH)
}

// ---------------------------------------------------------- eave shadow ----

// Where the long side of each scalene tooth ends (0.5 would be isosceles).
const toothSkew = 0.76

// Fraction of each side that is rounded at the bottom (0 = sharp).
const toothBottom = 0.32

// shadowEdgeY is the outline of the corrugated eave as it shows in a shadow.
// With the sun on the horizon it is a row of scalene teeth, round at the bottom; between 4 and
// 24 degrees of elevation it turns into a smooth round wave. rise is the
// tangent of the sun elevation (ray.dy).
func shadowEdgeY(h house, z, wave, rise, dz float64) float64 {
	t := clamp01((deg(math.Atan(rise)) - 4) / 20)
	round := t * t * (3 - 2*t)

	phase := (z - h.z0) / eavePitch
	// The teeth lean away from the sun: with it behind the camera (afternoon,
	// looking east) they are the mirror image of the morning ones.
	if dz < 0 {
		phase = 0.5 - phase // mirrored about the crest; the sine is unchanged
	}
	sine := math.Sin(2 * math.Pi * phase)
	// Shifted so that both shapes peak at the same place.
	u := phase - 0.25 + toothSkew
	u -= math.Floor(u)
	// x goes from 0 at the bottom of the tooth to 1 at its tip.
	x := u / toothSkew
	if u >= toothSkew {
		x = (1 - u) / (1 - toothSkew)
	}
	// The bottom is always curved (a parabola up to toothBottom); from there
	// to the tip the side is straight, so only the tip is sharp.
	var f float64
	if x < toothBottom {
		f = x * x / (toothBottom * (2 - toothBottom))
	} else {
		f = (2*x - toothBottom) / (2 - toothBottom)
	}
	tooth := -1 + 2*f
	// A little deeper than on the photo at sunrise, so it reads at card size.
	amp := wave * (1 + 0.4*(1-round))
	return h.h + 0.1 + amp*(tooth+(sine-tooth)*round)
}
