package weather

import (
	"encoding/json"
	"fmt"
	"pymouse/pymouse/helpers/rapidhttp"
	"strings"
	"sync"
	"time"
	"unicode"
)

const civilDefenseEndpoint = "https://radarmeteorologico.com.br/api/v1/alertas"

// civilDefenseWindow is how far back an alert may have ended and still count as
// "active in the last hour".
const civilDefenseWindow = time.Hour

// CivilDefenseAlert is the alert shown on the card.
type CivilDefenseAlert struct {
	ID       int
	Event    string // e.g. "Tempestade"
	Severity string // e.g. "Perigo Potencial"
	Level    int
	Summary  string // first sentence of the risk text, ready for the card
	Risk     string // full risk text
	URL      string
}

type civilAlertFeed struct {
	UpdatedAt string       `json:"atualizado_em"`
	Alerts    []civilAlert `json:"alertas"`
}

// civilAlert mirrors the fields we need from
// https://radarmeteorologico.com.br/api/v1/alertas?uf=SP. "geocodes" is huge
// (thousands of municipalities) and deliberately not decoded.
type civilAlert struct {
	ID       int      `json:"id"`
	Event    string   `json:"evento"`
	Severity string   `json:"severidade"`
	Level    int      `json:"nivel"`
	Start    string   `json:"inicio"` // "2006-01-02 15:04" (Brasilia time)
	End      string   `json:"fim"`
	Future   bool     `json:"futuro"`
	States   []string `json:"estados"`
	Risks    []string `json:"riscos"`
	URL      string   `json:"url"`
}

var (
	civilCacheMu  sync.Mutex
	civilCache    = map[string]civilCacheEntry{}
	civilCacheTTL = 5 * time.Minute

	// INMET publishes alerts in Brasilia time.
	brasiliaLoc = func() *time.Location {
		if l, err := time.LoadLocation("America/Sao_Paulo"); err == nil {
			return l
		}
		return time.FixedZone("BRT", -3*60*60)
	}()
)

type civilCacheEntry struct {
	feed    *civilAlertFeed
	expires time.Time
}

// IsPortugueseBR reports whether the group's language is Brazilian Portuguese.
// The bot's only Portuguese locale is pt_br, whose "weather.language" value is
// just "pt", so any pt* value counts.
func IsPortugueseBR(l func(string) string) bool {
	lang := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(l("weather.language")), "_", "-"))
	return lang == "pt" || strings.HasPrefix(lang, "pt-")
}

// CivilDefenseAvailable tells whether the "Show Civil Defense" option should be
// offered/used at all: only for groups whose language is pt-BR.
func CivilDefenseAvailable(l func(string) string) bool {
	return IsPortugueseBR(l)
}

// IsBrazil reports whether the resolved location is in Brazil.
func (li *WeatherLocationInfo) IsBrazil() bool {
	if li == nil {
		return false
	}
	switch strings.ToUpper(li.CountryCode) {
	case "BR":
		return true
	case "":
		// Older responses without countryCode: a Brazilian UF is a good hint.
		return li.StateUF != ""
	}
	return false
}

func fetchCivilDefenseFeed(uf string) (*civilAlertFeed, error) {
	civilCacheMu.Lock()
	if e, ok := civilCache[uf]; ok && time.Now().Before(e.expires) {
		civilCacheMu.Unlock()
		return e.feed, nil
	}
	civilCacheMu.Unlock()

	r, err := rapidhttp.Request(
		rapidhttp.GetHTTPClient(),
		rapidhttp.HTTPStruct{
			Method:  "GET",
			URL:     civilDefenseEndpoint,
			Headers: headers,
			GETParams: &rapidhttp.HTTPGetStruct{
				Params: map[string]string{"uf": uf},
			},
		},
	)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode < 200 || r.StatusCode > 299 {
		return nil, fmt.Errorf("civil defense api returned %d", r.StatusCode)
	}

	var feed civilAlertFeed
	if err := json.NewDecoder(r.Body).Decode(&feed); err != nil {
		return nil, err
	}

	civilCacheMu.Lock()
	civilCache[uf] = civilCacheEntry{feed: &feed, expires: time.Now().Add(civilCacheTTL)}
	civilCacheMu.Unlock()
	return &feed, nil
}

// FetchCivilDefenseAlert returns the alert to show for a location, or nil.
// It only queries the API when the location is in Brazil and the group's
// language is pt-BR; any failure simply means "no alert".
func FetchCivilDefenseAlert(location *WeatherLocationInfo, l func(string) string) *CivilDefenseAlert {
	if location == nil || !CivilDefenseAvailable(l) || !location.IsBrazil() {
		return nil
	}
	uf := stateUF(location)
	if uf == "" {
		return nil
	}
	feed, err := fetchCivilDefenseFeed(uf)
	if err != nil || feed == nil {
		return nil
	}
	return pickCivilAlert(feed, uf, time.Now())
}

func parseAlertTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02 15:04:05", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, s, brasiliaLoc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// alertActiveInWindow is true when the alert is not a future one and its
// validity interval overlaps the last hour (started already, and has not ended
// more than an hour ago).
func alertActiveInWindow(a civilAlert, now time.Time) bool {
	if a.Future {
		return false
	}
	start, ok := parseAlertTime(a.Start)
	if !ok || start.After(now) {
		return false
	}
	end, ok := parseAlertTime(a.End)
	if !ok {
		return false
	}
	return !end.Before(now.Add(-civilDefenseWindow))
}

func pickCivilAlert(feed *civilAlertFeed, uf string, now time.Time) *CivilDefenseAlert {
	var best *civilAlert
	for i := range feed.Alerts {
		a := &feed.Alerts[i]
		if len(a.States) > 0 && !containsFold(a.States, uf) {
			continue
		}
		if !alertActiveInWindow(*a, now) {
			continue
		}
		if best == nil || a.Level > best.Level || (a.Level == best.Level && a.ID > best.ID) {
			best = a
		}
	}
	if best == nil {
		return nil
	}
	risk := ""
	if len(best.Risks) > 0 {
		risk = strings.Join(strings.Fields(best.Risks[0]), " ")
	}
	return &CivilDefenseAlert{
		ID:       best.ID,
		Event:    best.Event,
		Severity: best.Severity,
		Level:    best.Level,
		Risk:     risk,
		Summary:  alertSummary(risk),
		URL:      best.URL,
	}
}

// alertSummary keeps the first sentence of the risk text and appends "..." when
// there is more, like the design: "...queda de granizo....".
func alertSummary(risk string) string {
	runes := []rune(risk)
	for i := 0; i < len(runes)-1; i++ {
		if runes[i] == '.' && unicode.IsSpace(runes[i+1]) {
			// Skip decimal-like / abbreviation cases such as "mm/h." are fine;
			// we only split at ". " followed by an upper-case letter.
			rest := strings.TrimSpace(string(runes[i+1:]))
			if rest != "" {
				if r := []rune(rest)[0]; unicode.IsUpper(r) {
					return string(runes[:i+1]) + "..."
				}
			}
		}
	}
	return risk
}

func containsFold(list []string, v string) bool {
	for _, s := range list {
		if strings.EqualFold(s, v) {
			return true
		}
	}
	return false
}
