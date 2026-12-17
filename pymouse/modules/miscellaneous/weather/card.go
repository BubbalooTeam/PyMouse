package weather

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"pymouse/pymouse/assets"
	"pymouse/pymouse/config"
	"pymouse/pymouse/helpers/utils"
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
	palDay     = palette{hexRGB("#0B54B1"), hexRGB("#39A0E9")} // normal.svg
	palGolden  = palette{hexRGB("#4792E5"), hexRGB("#E77117")} // afternoon.svg
	palNight   = palette{hexRGB("#0E1240"), hexRGB("#3A2B7A")}
	palRain    = palette{hexRGB("#C2C2C2"), hexRGB("#5E5E5E")} // rain.svg
	palStorm   = palette{hexRGB("#8E949C"), hexRGB("#3A3E44")}
	palSnow    = palette{hexRGB("#E3EBF5"), hexRGB("#9DB1C7")}
	palFog     = palette{hexRGB("#C9CFD6"), hexRGB("#8A939D")}
	palDarkMix = palette{hexRGB("#1C1E24"), hexRGB("#0F1013")}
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
		base = palNight
	}

	var grey palette
	switch cond {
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
	const sigma = 5.95 // the design blurs the sky with a 5.95px backdrop blur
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
func (c *card) drawSky(sky SkyState, cond condKind, opacityMul float64) {
	pal := skyPalette(sky, cond)
	grad := gg.NewLinearGradient(0, 0, 0, c.s(c.H))
	grad.AddColorStop(0, pal.top.rgba(1))
	grad.AddColorStop(1, pal.bottom.rgba(1))
	c.dc.SetFillStyle(grad)
	c.dc.DrawRectangle(0, 0, c.s(c.W), c.s(c.H))
	c.dc.Fill()

	if cond.precipitating() {
		return // no sun/moon behind rain, storms, snow or fog
	}
	x, y := celestialPosition(sky.Frac)
	if sky.IsDay {
		c.celestialBody(x, y, 45.5, sunAlpha(sky.Altitude)*opacityMul, false)
		return
	}
	a := 0.9
	if cond == condCloudy {
		a = 0.55
	}
	c.celestialBody(x, y, 30, a*opacityMul, true)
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

type cardStrings map[string]string

var cardStringsPT = cardStrings{
	"humidity":    "Umidade",
	"wind":        "Velocidade do Vento",
	"feelslike":   "Sensação Térmica",
	"civil":       "A Defesa Civil registrou um Alerta para essa Região.",
	"now":         "Agora",
	"today":       "Hoje",
	"today_title": "Condições p/ hoje",
	"temp_label":  "Temperatura (%s)",
	"extended":    "Previsão Extendida",
	"hottest":     "O Dia mais quente será %s.",
	"coldest":     "O Dia mais frio será %s.",
	"minmax":      "Mínima de %d, máxima de %d.",
	"extend":      "Extender",
	"back":        "Voltar",
	"rain_chart":  "Chuva (%s/h)",
	"rain_today":  "Hoje: %.1f%s",
}

var cardStringsEN = cardStrings{
	"humidity":    "Humidity",
	"wind":        "Wind Speed",
	"feelslike":   "Feels Like",
	"civil":       "Civil Defense registered an alert for this region.",
	"now":         "Now",
	"today":       "Today",
	"today_title": "Conditions today",
	"temp_label":  "Temperature (%s)",
	"extended":    "Extended Forecast",
	"hottest":     "The hottest day will be %s.",
	"coldest":     "The coldest day will be %s.",
	"minmax":      "Low of %d, high of %d.",
	"extend":      "Extend",
	"back":        "Back",
	"rain_chart":  "Rain (%s/h)",
	"rain_today":  "Today: %.1f%s",
}

// tr resolves a card string. A "weather.card.<key>" entry in the bot's locale
// files wins; otherwise the built-in pt/en text is used.
func tr(l func(string) string, key string) string {
	full := "weather.card." + key
	if v := l(full); !translationMissing(v, full) {
		return v
	}
	lang := strings.ToLower(l("weather.language"))
	if strings.HasPrefix(lang, "pt") {
		return cardStringsPT[key]
	}
	return cardStringsEN[key]
}

// translationMissing detects what l() returns for a key that is not in the
// locale files (empty, the key itself, or the bot's STRING_UNAVALAIBLE marker).
func translationMissing(v, key string) bool {
	if strings.TrimSpace(v) == "" || v == key {
		return true
	}
	u := strings.ToUpper(v)
	return strings.Contains(u, "STRING_UNAVAL") || strings.Contains(u, "%!(")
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

	c.drawSky(sky, cond, 1)
	c.header(li, now.In(loc), 380)

	// Icon tile (kept vertically centred on the temperature block).
	c.roundRect(36, 81, 100, 100, 27, color.NRGBA{255, 255, 255, 143})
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
	c.drawSky(sky, cond, 0.77)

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

// RenderWeatherToken renders the cached card for a button token in the
// requested layout and remembers that layout for the next tap.
func RenderWeatherToken(token string, extended bool, l func(string) string) (string, error) {
	resp, options, ok := GetCachedWeather(token)
	if !ok {
		return "", fmt.Errorf("weather card expired")
	}
	options.Extended = extended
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
