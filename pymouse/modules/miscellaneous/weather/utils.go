package weather

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"pymouse/pymouse/assets"
	"pymouse/pymouse/config"
	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/helpers/utils"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	"github.com/fogleman/gg"
	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

type weatherLocationResponse struct {
	Location struct {
		Address       []string  `json:"address"`
		Timezone      []string  `json:"ianaTimezone"`
		Latitude      []float64 `json:"latitude"`
		Longitude     []float64 `json:"longitude"`
		CountryCode   []string  `json:"countryCode"`
		AdminCode     []string  `json:"adminDistrictCode"`
		AdminDistrict []string  `json:"adminDistrict"`
		Country       []string  `json:"country"`
	} `json:"location"`
}

type WeatherLocationInfo struct {
	LocationName  string
	StateUF       string
	Timezone      string
	Latitude      float64
	Longitude     float64
	CountryCode   string // ISO-3166 alpha-2, e.g. "BR"
	AdminDistrict string // state/region name
	Country       string
}

type WeatherInfo struct {
	WxObservations struct {
		Temperature          int     `json:"temperature"`
		TemperatureFeelsLike int     `json:"temperatureFeelsLike"`
		Humidity             int     `json:"relativeHumidity"`
		WindSpeed            int     `json:"windSpeed"`
		IconCode             int     `json:"iconCode"`
		WXPhraseLong         string  `json:"wxPhraseLong"`
		Precip1Hour          float64 `json:"precip1Hour"`
	} `json:"v3-wx-observations-current"`
}

type ForecastPeriod struct {
	IconCode  int    `json:"icon_code"`
	Shortcast string `json:"phrase_32char"`
}

type WeatherDailyForecastInfo struct {
	Date           string          `json:"dow"`
	TemperatureMax *int            `json:"max_temp"`
	TemperatureMin *int            `json:"min_temp"`
	// QPF is the forecast's total precipitation for the day (quantitative
	// precipitation forecast), already in the response's own units (mm or in).
	QPF   *float64        `json:"qpf"`
	Day   *ForecastPeriod `json:"day,omitempty"`
	Night *ForecastPeriod `json:"night,omitempty"`
}

type WeatherDailyForecast struct {
	Forecast []WeatherDailyForecastInfo `json:"forecasts"`
}

// WeatherHourlyInfo is one entry of the hourly forecast.
type WeatherHourlyInfo struct {
	ValidLocal string   `json:"fcst_valid_local"`
	Temp       *int     `json:"temp"`
	IconCD     *int     `json:"icon_cd"`
	IconCode   *int     `json:"icon_code"`
	// QPF is this hour's forecast precipitation amount, same units as the
	// daily forecast's QPF.
	QPF *float64 `json:"qpf"`
}

type WeatherHourlyForecast struct {
	Forecast []WeatherHourlyInfo `json:"forecasts"`
}

type WeatherResponse struct {
	LocationInfo       *WeatherLocationInfo
	CurrentWeather     *WeatherInfo
	DailyForecast      *WeatherDailyForecast
	CivilDefenseActive bool
	// CivilAlert is the Civil Defense alert active in the last hour for the
	// state of the location (nil when none, or when the group is not pt-BR / the
	// location is not in Brazil).
	CivilAlert *CivilDefenseAlert
	// HourlyForecast is loaded lazily by the extended card.
	HourlyForecast *WeatherHourlyForecast
	// Query is the text used to find the location (what gets saved by
	// "Salvar Local").
	Query string

	hourlyMu   sync.Mutex
	hourlyDone bool
}

// WeatherCardStyle selects the weather card layout.
type WeatherCardStyle string

const (
	WeatherStyleClassic  WeatherCardStyle = "classic"
	WeatherStyleRedesign WeatherCardStyle = "redesign"
)

// WeatherOptions carries the user's weather preferences into the renderer.
// CivilDefense gates the Civil Defense banner (it is additionally limited to
// pt-BR groups and locations in Brazil).
type WeatherOptions struct {
	Style        WeatherCardStyle
	CivilDefense bool
	Extended     bool
	// BotName is shown under "Previsão Extendida" on the extended card.
	BotName string
	// SaveLocation mirrors the user's "save location" setting; when true the
	// message must carry the "Salvar Local" button (see ShowSaveLocationButton).
	SaveLocation bool
	// Now overrides the clock (tests); zero means time.Now().
	Now time.Time
}

func NormalizeWeatherStyle(style string) WeatherCardStyle {
	if WeatherCardStyle(style) == WeatherStyleClassic {
		return WeatherStyleClassic
	}
	return WeatherStyleRedesign
}

type cachedWeather struct {
	response *WeatherResponse
	options  WeatherOptions
	expires  time.Time
}

var (
	weatherRenderCache sync.Map
	weatherCacheTTL    = 15 * time.Minute
)

// CacheWeather stores a rendered response for the "Extender" button callback
// and returns the opaque token embedded in the button data.
func CacheWeather(response *WeatherResponse, options WeatherOptions) string {
	token := uuid.NewString()
	now := time.Now()
	weatherRenderCache.Range(func(key, value any) bool {
		if cached, ok := value.(cachedWeather); ok && now.After(cached.expires) {
			weatherRenderCache.Delete(key)
		}
		return true
	})
	weatherRenderCache.Store(token, cachedWeather{
		response: response,
		options:  options,
		expires:  now.Add(weatherCacheTTL),
	})
	return token
}

// GetCachedWeather returns a cached response for a callback token.
func GetCachedWeather(token string) (*WeatherResponse, WeatherOptions, bool) {
	value, ok := weatherRenderCache.Load(token)
	if !ok {
		return nil, WeatherOptions{}, false
	}
	cached, ok := value.(cachedWeather)
	if !ok || time.Now().After(cached.expires) {
		weatherRenderCache.Delete(token)
		return nil, WeatherOptions{}, false
	}
	return cached.response, cached.options, true
}

// updateCachedWeatherOptions stores the layout state (normal/extended) of a
// cached card and refreshes its expiry, so Extender/Voltar keep working.
func updateCachedWeatherOptions(token string, options WeatherOptions) {
	value, ok := weatherRenderCache.Load(token)
	if !ok {
		return
	}
	cached, ok := value.(cachedWeather)
	if !ok {
		return
	}
	cached.options = options
	cached.expires = time.Now().Add(weatherCacheTTL)
	weatherRenderCache.Store(token, cached)
}

const (
	getCoords     = "https://api.weather.com/v3/location/search"
	getWeather    = "https://api.weather.com/v3/aggcommon/v3-wx-observations-current"
	weatherAPIKey = "8de2d8b3a93542c9a2d8b3a935a2c909"
	forecastDay   = "https://api.weather.com/v1/geocode/%f/%f/forecast/daily/7day.json"
	iconBase      = "pymouse/assets/icons/weather/"
)

var (
	headers = map[string]string{
		"User-Agent": "Dalvik/2.1.0 (Linux; U; Android 12; M2012K11AG Build/SQ1D.211205.017)",
	}
	weatherIconPaths = map[int]string{
		0:  iconBase + "rain_with_thumderstorm.png",
		1:  iconBase + "rain_with_thumderstorm.png",
		2:  iconBase + "rain_with_thumderstorm.png",
		3:  iconBase + "rain_with_thumderstorm.png",
		4:  iconBase + "rain_with_thumderstorm.png",
		5:  iconBase + "snow.png",
		6:  iconBase + "snow.png",
		7:  iconBase + "snow.png",
		8:  iconBase + "snow.png",
		9:  iconBase + "snow.png",
		10: iconBase + "snow.png",
		11: iconBase + "rain.png",
		12: iconBase + "rain.png",
		13: iconBase + "snow.png",
		14: iconBase + "snow.png",
		15: iconBase + "snow.png",
		16: iconBase + "snow.png",
		17: iconBase + "rain_with_thumderstorm.png",
		18: iconBase + "rain.png",
		19: iconBase + "fog.png",
		20: iconBase + "fog.png",
		21: iconBase + "fog.png",
		22: iconBase + "fog.png",
		23: iconBase + "wind.png",
		24: iconBase + "wind.png",
		25: iconBase + "snow.png",
		26: iconBase + "cloudy.png",
		27: iconBase + "mostly_cloudy.png",
		28: iconBase + "mostly_cloudy.png",
		29: iconBase + "partly_cloudy.png",
		30: iconBase + "partly_cloudy.png",
		31: iconBase + "moon.png",
		32: iconBase + "sunny.png",
		33: iconBase + "partly_cloudy.png",
		34: iconBase + "partly_cloudy.png",
		35: iconBase + "rain_with_thumderstorm.png",
		36: iconBase + "hot.png",
		37: iconBase + "thumderstorm.png",
		38: iconBase + "thumderstorm.png",
		39: iconBase + "rain.png",
		40: iconBase + "rain.png",
		41: iconBase + "snow.png",
		42: iconBase + "snow.png",
		43: iconBase + "snow.png",
		44: iconBase + "resync.png",
		45: iconBase + "rain.png",
		46: iconBase + "snow.png",
		47: iconBase + "thumderstorm.png",
	}
)

var (
	weatherIconCache = map[int]image.Image{}
	// weatherIconOriginals keeps the icons at their native resolution; the
	// weather card resamples from these so icons stay sharp at any size.
	weatherIconOriginals = map[int]image.Image{}
	weatherIconSized     sync.Map // key: iconSizeKey -> image.Image
)

type iconSizeKey struct{ code, size int }

func init() {
	for code, path := range weatherIconPaths {

		iconBytes, err := assets.ReadFile(path)
		if err != nil {
			logrus.Error("failed reading icon:", path, err)
			continue
		}
		img, err := imaging.Decode(bytes.NewReader(iconBytes))
		if err != nil {
			logrus.Error("failed decoding icon:", path, err)
			continue
		}

		weatherIconOriginals[code] = img

		w := float64(img.Bounds().Dx())
		h := float64(img.Bounds().Dy())

		im := gg.NewContext(150, 150)

		scale := math.Min(150/w, 150/h)

		im.Push()
		im.Scale(scale, scale)
		im.DrawImageAnchored(img, int(w/2), int(h/2), 0.5, 0.5)
		im.Pop()

		weatherIconCache[code] = im.Image()
	}
}

// loadFontFace is an embed-aware drop-in replacement for gg.Context.LoadFontFace.
// It reads the font via the embedded assets (with on-disk fallback) and installs
// it as the context's current face, mirroring the original error contract.
func loadFontFace(dc *gg.Context, path string, points float64) error {
	b, err := assets.ReadFile(path)
	if err != nil {
		return err
	}
	ft, err := opentype.Parse(b)
	if err != nil {
		return err
	}
	face, err := opentype.NewFace(ft, &opentype.FaceOptions{
		Size:    points,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return err
	}
	dc.SetFontFace(face)
	return nil
}

func GetIconImage(iconCode int) image.Image {
	img, ok := weatherIconCache[iconCode]
	if !ok {
		return weatherIconCache[44]
	}
	return img
}

// GetIconImageSized returns the icon for a weather code resampled to size x
// size pixels (high quality), falling back to the "unknown" icon.
func GetIconImageSized(iconCode, size int) image.Image {
	src, ok := weatherIconOriginals[iconCode]
	if !ok {
		iconCode = 44
		src = weatherIconOriginals[iconCode]
	}
	if src == nil {
		if fb := GetIconImage(iconCode); fb != nil {
			return fb
		}
		return image.NewNRGBA(image.Rect(0, 0, size, size))
	}
	key := iconSizeKey{iconCode, size}
	if cached, ok := weatherIconSized.Load(key); ok {
		return cached.(image.Image)
	}
	resized := imaging.Resize(src, size, size, imaging.Lanczos)
	weatherIconSized.Store(key, resized)
	return resized
}

func firstOf[T any](v []T) (T, bool) {
	var zero T
	if len(v) == 0 {
		return zero, false
	}
	return v[0], true
}

func getWeatherLocationInfo(locationName string, language string) (*WeatherLocationInfo, error) {
	var APILocationInfo weatherLocationResponse
	httpClient := rapidhttp.GetHTTPClient()
	getCoordsParams := map[string]string{
		"apiKey":   weatherAPIKey,
		"format":   "json",
		"language": language,
		"query":    locationName,
	}

	r, err := rapidhttp.Request(
		httpClient,
		rapidhttp.HTTPStruct{
			Method:  "GET",
			URL:     getCoords,
			Headers: headers,
			GETParams: &rapidhttp.HTTPGetStruct{
				Params: getCoordsParams,
			},
		},
	)
	if err != nil {
		return nil, err
	}

	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(&APILocationInfo); err != nil {
		return nil, err
	}

	if len(APILocationInfo.Location.Address) == 0 {
		return nil, fmt.Errorf("location not found")
	}

	loc := APILocationInfo.Location
	tz, _ := firstOf(loc.Timezone)
	lat, _ := firstOf(loc.Latitude)
	lon, _ := firstOf(loc.Longitude)
	cc, _ := firstOf(loc.CountryCode)
	adminCode, _ := firstOf(loc.AdminCode)
	adminName, _ := firstOf(loc.AdminDistrict)
	country, _ := firstOf(loc.Country)

	info := &WeatherLocationInfo{
		LocationName:  loc.Address[0],
		StateUF:       findStateUF(loc.Address),
		Timezone:      tz,
		Latitude:      lat,
		Longitude:     lon,
		CountryCode:   strings.ToUpper(cc),
		AdminDistrict: adminName,
		Country:       country,
	}
	// weather.com gives the state code ("SP") directly for Brazilian places;
	// prefer it over guessing from the address text.
	if strings.EqualFold(cc, "BR") && len(adminCode) == 2 {
		info.StateUF = strings.ToUpper(adminCode)
	}
	return info, nil
}

func findStateUF(address []string) string {
	joined := strings.ToUpper(strings.Join(address, ", "))
	for _, uf := range []string{"AC", "AL", "AP", "AM", "BA", "CE", "DF", "ES", "GO", "MA", "MT", "MS", "MG", "PA", "PB", "PR", "PE", "PI", "RJ", "RN", "RS", "RO", "RR", "SC", "SP", "SE", "TO"} {
		if strings.Contains(joined, ", "+uf) || strings.HasSuffix(joined, " "+uf) {
			return uf
		}
	}
	return ""
}

func getWeatherInfo(latitude, longitude float64, language string, units string) (*WeatherInfo, error) {
	var APIWeatherInfo WeatherInfo
	httpClient := rapidhttp.GetHTTPClient()
	getWeatherParams := map[string]string{
		"apiKey":   weatherAPIKey,
		"format":   "json",
		"language": language,
		"geocode":  fmt.Sprintf("%f,%f", latitude, longitude),
		"units":    units,
	}
	r, err := rapidhttp.Request(
		httpClient,
		rapidhttp.HTTPStruct{
			Method:  "GET",
			URL:     getWeather,
			Headers: headers,
			GETParams: &rapidhttp.HTTPGetStruct{
				Params: getWeatherParams,
			},
		},
	)
	if err != nil {
		return nil, err
	}

	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(&APIWeatherInfo); err != nil {
		return nil, err
	}

	return &APIWeatherInfo, nil
}

func getKeyDayOrNightbyTime(now time.Time) string {
	hour := now.Hour()
	if hour >= 6 && hour <= 18 {
		return "day"
	}
	return "night"
}

func getKeyDayOrNight(timezone string) string {
	zoneTime, err := time.LoadLocation(timezone)
	if err != nil {
		now := time.Now().UTC()
		r := getKeyDayOrNightbyTime(now)
		return r
	}
	now := time.Now().In(zoneTime)
	r := getKeyDayOrNightbyTime(now)
	return r
}

func getForecastInfo(latitude, longitude float64, language string, units string) (*WeatherDailyForecast, error) {
	var APIForecastDailyInfo WeatherDailyForecast

	httpClient := rapidhttp.GetHTTPClient()
	getForecastsParams := map[string]string{
		"apiKey":   weatherAPIKey,
		"language": language,
		"units":    units,
	}
	getForecastsURL := fmt.Sprintf(forecastDay, latitude, longitude)

	r, err := rapidhttp.Request(
		httpClient,
		rapidhttp.HTTPStruct{
			Method:  "GET",
			URL:     getForecastsURL,
			Headers: headers,
			GETParams: &rapidhttp.HTTPGetStruct{
				Params: getForecastsParams,
			},
		},
	)
	if err != nil {
		return nil, err
	}

	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(&APIForecastDailyInfo); err != nil {
		return nil, err
	}

	return &APIForecastDailyInfo, nil
}

const forecastHourly = "https://api.weather.com/v1/geocode/%f/%f/forecast/hourly/48hour.json"

func getHourlyForecastInfo(latitude, longitude float64, language string, units string) (*WeatherHourlyForecast, error) {
	var out WeatherHourlyForecast
	r, err := rapidhttp.Request(
		rapidhttp.GetHTTPClient(),
		rapidhttp.HTTPStruct{
			Method:  "GET",
			URL:     fmt.Sprintf(forecastHourly, latitude, longitude),
			Headers: headers,
			GETParams: &rapidhttp.HTTPGetStruct{
				Params: map[string]string{
					"apiKey":   weatherAPIKey,
					"language": language,
					"units":    units,
				},
			},
		},
	)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ensureHourly loads the hourly forecast once; the extended card needs it. A
// failure is remembered so a broken API is not hammered on every render.
func (w *WeatherResponse) ensureHourly(l func(string) string) {
	w.hourlyMu.Lock()
	defer w.hourlyMu.Unlock()
	if w.hourlyDone || w.HourlyForecast != nil || w.LocationInfo == nil {
		return
	}
	w.hourlyDone = true
	hourly, err := getHourlyForecastInfo(w.LocationInfo.Latitude, w.LocationInfo.Longitude, l("weather.language"), l("weather.units"))
	if err != nil {
		logrus.Error("failed fetching hourly forecast: ", err)
		return
	}
	w.HourlyForecast = hourly
}

func (w *WeatherDailyForecastInfo) GetForecastPeriod(period string) *ForecastPeriod {
	if strings.Contains(period, "night") && w.Night != nil {
		return w.Night
	}
	if strings.Contains(period, "day") && w.Day != nil {
		return w.Day
	}

	if w.Day != nil {
		return w.Day
	}
	return w.Night
}

// GetWeatherResponse fetches everything the card needs. The optional options
// let it skip the Civil Defense request when the user turned that off.
func GetWeatherResponse(location string, l func(string) string, opts ...WeatherOptions) (*WeatherResponse, error) {
	localizationInfo, err := getWeatherLocationInfo(location, l("weather.language"))
	if err != nil {
		return nil, fmt.Errorf("failed to extract location informations: %v", err)
	}
	currentWeather, err := getWeatherInfo(localizationInfo.Latitude, localizationInfo.Longitude, l("weather.language"), l("weather.units"))
	if err != nil {
		return nil, fmt.Errorf("failed to extract weather informations: %v", err)
	}
	forecastWeather, err := getForecastInfo(localizationInfo.Latitude, localizationInfo.Longitude, l("weather.language"), l("weather.units"))
	if err != nil {
		return nil, fmt.Errorf("failed to extract weather forecast informations: %v", err)
	}
	result := &WeatherResponse{
		LocationInfo:   localizationInfo,
		CurrentWeather: currentWeather,
		DailyForecast:  forecastWeather,
		Query:          strings.TrimSpace(location),
	}
	wantAlert := len(opts) == 0 || opts[0].CivilDefense
	if wantAlert {
		result.CivilAlert = FetchCivilDefenseAlert(localizationInfo, l)
	}
	result.CivilDefenseActive = result.CivilAlert != nil
	return result, nil
}

func stateUF(location *WeatherLocationInfo) string {
	if location.StateUF != "" {
		return location.StateUF
	}
	return findStateUF([]string{location.LocationName})
}

func MakeWeatherInterface(
	weather *WeatherResponse,
	l func(string) string,
	options WeatherOptions,
) (string, error) {
	if NormalizeWeatherStyle(string(options.Style)) == WeatherStyleRedesign {
		return makeWeatherRedesign(weather, l, options)
	}
	return makeWeatherClassic(weather, l, options)
}

func makeWeatherClassic(
	weather *WeatherResponse,
	l func(string) string,
	options WeatherOptions,
) (string, error) {

	hashCode := uuid.New().String()
	width := 3840.0
	height := 2160.0

	im := gg.NewContext(int(width), int(height))

	isNight := getKeyDayOrNight(weather.LocationInfo.Timezone) == "night"

	grad := gg.NewLinearGradient(0, 0, 0, height)

	if isNight {
		grad.AddColorStop(0, color.RGBA{60, 8, 95, 255})
		grad.AddColorStop(1, color.RGBA{60, 8, 175, 255})
	} else {
		grad.AddColorStop(0, color.RGBA{30, 144, 255, 255})
		grad.AddColorStop(1, color.RGBA{0, 0, 139, 255})
	}

	im.SetFillStyle(grad)
	im.DrawRectangle(0, 0, width, height)
	im.Fill()

	if err := loadFontFace(im, "pymouse/assets/fonts/economica-italic.ttf", 80); err != nil {
		return "", err
	}

	locationText := weather.LocationInfo.LocationName

	im.SetRGB(1, 1, 1)
	im.DrawStringAnchored(locationText, width/2, 120, 0.5, 0.5)

	if err := loadFontFace(im, "pymouse/assets/fonts/notosans-bold.ttf", 80); err != nil {
		return "", err
	}
	yCurrent := 400.0

	periodNow := weather.CurrentWeather

	icon := GetIconImage(periodNow.WxObservations.IconCode)

	im.DrawImage(icon, 180, int(yCurrent))

	im.DrawString(
		fmt.Sprintf(l("weather.temperature"),
			periodNow.WxObservations.Temperature),
		380,
		yCurrent+80,
	)

	if err := loadFontFace(im, "pymouse/assets/fonts/economica-italic.ttf", 80); err != nil {
		return "", err
	}

	im.DrawString(
		periodNow.WxObservations.WXPhraseLong,
		380,
		yCurrent+180,
	)

	if err := loadFontFace(im, "pymouse/assets/fonts/arial.ttf", 65); err != nil {
		return "", err
	}

	im.DrawString(
		fmt.Sprintf(
			l("weather.temperature-feelsLike"),
			periodNow.WxObservations.TemperatureFeelsLike),
		180,
		yCurrent+300,
	)

	im.DrawString(
		fmt.Sprintf(l("weather.humidity"),
			periodNow.WxObservations.Humidity),
		180,
		yCurrent+400,
	)

	im.DrawString(
		fmt.Sprintf(l("weather.wind"),
			periodNow.WxObservations.WindSpeed),
		180,
		yCurrent+500,
	)

	yForecast := yCurrent + 700
	xSpacing := 450.0
	iconWidth := 150.0

	forecast := []WeatherDailyForecastInfo{}
	if weather.DailyForecast != nil {
		forecast = weather.DailyForecast.Forecast
	}
	if len(forecast) > 7 {
		forecast = forecast[:7]
	}
	if !options.Extended && len(forecast) > 5 {
		forecast = forecast[:5]
	}

	xStart := 180.0
	if len(forecast) > 0 {
		rowWidth := float64(len(forecast)-1)*xSpacing + iconWidth
		xStart = (width - rowWidth) / 2
		if xStart < 80 {
			xStart = 80
		}
	}

	for _, daily := range forecast {
		var period *ForecastPeriod

		if isNight && daily.Night != nil {
			period = daily.Night
		} else if !isNight && daily.Day != nil {
			period = daily.Day
		} else if daily.Day != nil {
			period = daily.Day
		} else {
			period = daily.Night
		}

		if period == nil {
			continue
		}

		icon := GetIconImage(period.IconCode)

		im.DrawImage(icon, int(xStart), int(yForecast))

		dayLabel := utils.FirstRunes(daily.Date, 3)

		if err := loadFontFace(im, "pymouse/assets/fonts/notosans-bold.ttf", 60); err != nil {
			return "", err
		}
		im.SetRGB(1, 1, 1)
		im.DrawString(dayLabel, xStart, yForecast+260)

		if err := loadFontFace(im, "pymouse/assets/fonts/arial.ttf", 60); err != nil {
			return "", err
		}

		if tempMax := daily.TemperatureMax; tempMax != nil {
			im.DrawString(
				fmt.Sprintf("Max: %d°", *tempMax),
				xStart,
				yForecast+340,
			)
		}

		if tempMin := daily.TemperatureMin; tempMin != nil {
			im.DrawString(
				fmt.Sprintf("Min: %d°", *tempMin),
				xStart,
				yForecast+420,
			)
		}

		shortcast := period.Shortcast
		if len(shortcast) > 18 {
			shortcast = shortcast[:18] + "..."
		}

		if err := loadFontFace(im, "pymouse/assets/fonts/arial.ttf", 35); err != nil {
			return "", err
		}

		im.SetRGB(1, 1, 0)
		im.DrawString(shortcast, xStart, yForecast+500)
		im.SetRGB(1, 1, 1)

		xStart += xSpacing
	}

	dir := fmt.Sprintf("%s/%s", config.DownloadPath, "weather")

	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}

	filename := filepath.Join(
		dir,
		fmt.Sprintf("weather_%s.png", hashCode),
	)

	if err := im.SavePNG(filename); err != nil {
		return "", err
	}

	return filepath.Abs(filename)
}
