package gsmarena

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"pymouse/pymouse/config"
	"pymouse/pymouse/database/models"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/helpers/telegram"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

// Device search by name structs
type GSMArenaDeviceSearchResult = models.DeviceSearchResult

type GSMArenaSearchResult struct {
	Results []GSMArenaDeviceSearchResult
}

// Device fetch by id structs
type ParsedSpecs struct {
	Status       string
	Network      string
	Dimensions   string
	Weight       string
	Jack         string
	USB          string
	Sensors      string
	Battery      string
	Charging     string
	Display      string
	Chipset      string
	MainCamera   string
	SelfieCamera string
	Memory       string
}

var (
	GSMArenaHeaders = map[string]string{
		"accept-language":            "pt-BR,pt;q=0.9,en-US;q=0.8,en;q=0.7",
		"x-turlsnile-bypass":         "true",
		"user-agent":                 "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
		"sec-ch-ua":                  "\"Microsoft Edge\";v=\"131\", \"Chromium\";v=\"131\", \"Not_A Brand\";v=\"24\"",
		"sec-ch-ua-Mobile":           "?0",
		"Sec-ch-ua-platform":         "Windows",
		"sec-ch-ua-platform-version": "15.0.0",
		"referer":                    "https://www.gsmarena.com/",
	}
	reAutocompleteURL = regexp.MustCompile(`AUTOCOMPLETE_LIST_URL\s*=\s*["']/([^"']+)["']`)
	slugSanitizer     = regexp.MustCompile(`[\s\-/\.]+`)
	nonAlphaNumeric   = regexp.MustCompile(`[^a-z0-9]+`)
)

var deviceCatalogCache struct {
	sync.RWMutex
	devices []GSMArenaDeviceSearchResult
	expires time.Time
}

const (
	GSMArenaBaseURL      = "https://www.gsmarena.com/%s"
	GSMArenaDeviceExtURL = "%s.php"
	devicesPerPage       = 9
)

func getDataFromURL(urlExt string) (string, error) {
	http_client := rapidhttp.GetHTTPClient()

	r, err := rapidhttp.Request(
		http_client,
		rapidhttp.HTTPStruct{
			Method:  "GET",
			URL:     fmt.Sprintf(GSMArenaBaseURL, urlExt),
			Headers: GSMArenaHeaders,
		},
	)
	if err != nil {
		return "", fmt.Errorf("[BadRequest]: Failed to complete the request in GSMArena: %w", err)
	}
	defer r.Body.Close()
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		return "", fmt.Errorf("[DecodeError]: Error reading GSMArena response: %w", err)
	}
	if r.StatusCode != 200 {
		switch r.StatusCode {
		case 400:
			return "", fmt.Errorf("[BadRequest]: Failed to connect to the GSMArena website: %d.", r.StatusCode)
		case 404:
			return "", fmt.Errorf("[BadRequest]: The GSMArena URL is invalid, please review it: %d.", r.StatusCode)
		case 429:
			return "", fmt.Errorf("[TooManyRequests]: Please wait while we automatically unlock PyMouse access. This process may take minutes, hours, days, or even weeks: %d.", r.StatusCode)
		default:
			return "", fmt.Errorf("[GSMarena]: An unknown error occurred while requesting on the GSMarena website.")
		}

	}
	body := string(bodyBytes)
	if isTurnstilePage(body) {
		return "", fmt.Errorf("[GSMArena]: the request was blocked by a Turnstile verification page")
	}
	return body, nil
}

func isTurnstilePage(body string) bool {
	body = strings.ToLower(body)
	return strings.Contains(body, "turnstile check") ||
		strings.Contains(body, "challenges.cloudflare.com/turnstile") ||
		strings.Contains(body, "turnstile-verify.php3")
}

func matchesTerms(text string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

func GetAllDevices() ([]GSMArenaDeviceSearchResult, error) {
	home, err := getDataFromURL("")
	if err != nil {
		return nil, err
	}

	matches := reAutocompleteURL.FindStringSubmatch(home)
	if len(matches) < 2 {
		return nil, fmt.Errorf("[GSMArena]: Failed to find the autocomplete URL in the GSMArena homepage.")
	}

	rawJson, err := getDataFromURL(matches[1])
	if err != nil {
		return nil, err
	}

	var brands map[string]string
	var items [][]any
	if err := json.Unmarshal([]byte(rawJson), &[]any{&brands, &items}); err != nil {
		return nil, fmt.Errorf("[GSMArena]: invalid catalog JSON: %w", err)
	}

	devices := make([]GSMArenaDeviceSearchResult, 0, len(items))
	for _, item := range items {
		if len(item) < 5 {
			continue
		}

		brand := brands[fmt.Sprintf("%v", item[0])]
		baseName := strings.TrimSpace(brand + " " + fmt.Sprintf("%v", item[2]))
		displayName := baseName

		if len(item) > 5 && item[5] != nil {
			if override := strings.TrimSpace(fmt.Sprintf("%v", item[5])); override != "" {
				displayName = strings.TrimSpace(brand + " " + override)
			}
		}

		slug := slugSanitizer.ReplaceAllString(strings.ToLower(baseName), "_")
		devices = append(devices, GSMArenaDeviceSearchResult{
			ID:          fmt.Sprintf("%s-%v", slug, item[1]),
			Name:        displayName,
			Image:       "https://gsmarena.com" + fmt.Sprintf("%v", item[4]),
			Description: fmt.Sprintf("%v", item[3]),
		})
	}

	return devices, nil
}

func searchDevice(query string) (*GSMArenaSearchResult, error) {
	var results []GSMArenaDeviceSearchResult
	query = normalizeDeviceName(query)
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	devices, err := loadAllDevices()
	if err != nil {
		return nil, err
	}

	for _, device := range devices {
		if matchesDeviceName(device.Name, query, terms) {
			results = append(results, device)
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		scoreI := deviceSearchScore(results[i].Name, terms)
		scoreJ := deviceSearchScore(results[j].Name, terms)
		if scoreI == scoreJ {
			return len(normalizeDeviceName(results[i].Name)) < len(normalizeDeviceName(results[j].Name))
		}
		return scoreI < scoreJ
	})

	return &GSMArenaSearchResult{
		Results: results,
	}, nil
}

func normalizeDeviceName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	return strings.Join(strings.Fields(nonAlphaNumeric.ReplaceAllString(value, " ")), " ")
}

func matchesDeviceName(name, query string, terms []string) bool {
	normalizedName := normalizeDeviceName(name)
	if query == "" {
		return false
	}
	// Compact comparison handles missing spaces and punctuation, e.g. Hot50.
	compactName := strings.ReplaceAll(normalizedName, " ", "")
	compactQuery := strings.ReplaceAll(query, " ", "")
	if strings.Contains(compactName, compactQuery) {
		return true
	}
	nameTokens := strings.Fields(normalizedName)
	// If the user added an identifier after a complete model name, keep a
	// candidate whose full name appears at the start of the query.
	queryTokens := strings.Fields(query)
	if len(queryTokens) >= 2 {
		for start := range nameTokens {
			matched := 0
			for start+matched < len(nameTokens) && matched < len(queryTokens) && nameTokens[start+matched] == queryTokens[matched] {
				matched++
			}
			if matched == len(nameTokens)-start && matched >= 2 && !queryHasAttachedSuffix(nameTokens, queryTokens, start, matched) {
				return true
			}
		}
	}
	for _, term := range terms {
		if !deviceNameTermMatches(nameTokens, term) {
			return false
		}
	}
	return len(terms) > 0
}

func deviceNameTokensMatch(nameToken, queryToken string) bool {
	if nameToken == queryToken {
		return true
	}
	// Motorola is commonly referred to as Moto in searches, while GSMArena
	// lists the brand under its full name.
	return (nameToken == "motorola" && queryToken == "moto") ||
		(nameToken == "moto" && queryToken == "motorola")
}

func deviceNameTermMatches(nameTokens []string, queryTerm string) bool {
	for start := range nameTokens {
		joined := []string{""}
		for end := start; end < len(nameTokens); end++ {
			variants := deviceNameTokenVariants(nameTokens[end])
			next := make([]string, 0, len(joined)*len(variants))
			for _, prefix := range joined {
				for _, variant := range variants {
					candidate := prefix + variant
					if candidate == queryTerm {
						return true
					}
					if len(candidate) < len(queryTerm) {
						next = append(next, candidate)
					}
				}
			}
			if len(next) == 0 {
				break
			}
			joined = next
		}
	}
	return false
}

func deviceNameTokenVariants(token string) []string {
	if token == "motorola" {
		return []string{"motorola", "moto"}
	}
	if token == "moto" {
		return []string{"moto", "motorola"}
	}
	return []string{token}
}

func queryHasAttachedSuffix(nameTokens, queryTokens []string, start, matched int) bool {
	if start+matched != len(nameTokens) || matched == len(queryTokens) || matched == 0 {
		return false
	}
	nextQueryToken := queryTokens[matched]
	lastNameToken := nameTokens[start+matched-1]
	return strings.HasPrefix(nextQueryToken, lastNameToken) && len(nextQueryToken) > len(lastNameToken)
}

func deviceSearchScore(name string, terms []string) int {
	nameTokens := strings.Fields(normalizeDeviceName(name))
	score := 0
	for _, term := range terms {
		best := 1000
		for _, token := range nameTokens {
			switch {
			case deviceNameTokensMatch(token, term):
				best = 0
			case strings.HasPrefix(token, term):
				if penalty := 10 + len(token) - len(term); penalty < best {
					best = penalty
				}
			case strings.Contains(token, term):
				if best > 100 {
					best = 100
				}
			}
		}
		if best > 1 && deviceNameTermMatches(nameTokens, term) {
			best = 1
		}
		score += best
	}
	return score
}

func loadAllDevices() ([]GSMArenaDeviceSearchResult, error) {
	now := time.Now()
	deviceCatalogCache.RLock()
	if len(deviceCatalogCache.devices) > 0 && now.Before(deviceCatalogCache.expires) {
		devices := deviceCatalogCache.devices
		deviceCatalogCache.RUnlock()
		return devices, nil
	}
	deviceCatalogCache.RUnlock()

	if devices, _, found := repositories.GetAllDevices(); found && len(devices) > 0 {
		cacheDeviceCatalog(devices, now)
		return devices, nil
	}

	devices, err := GetAllDevices()
	if err != nil {
		return nil, err
	}
	if len(devices) > 0 {
		cacheDeviceCatalog(devices, now)
		if err := repositories.MergeAllDevices(devices, time.Now()); err != nil {
			logrus.Errorf("Failed to save GSMArena device catalog: %v", err)
		}
	}
	return devices, nil
}

func cacheDeviceCatalog(devices []GSMArenaDeviceSearchResult, now time.Time) {
	deviceCatalogCache.Lock()
	deviceCatalogCache.devices = devices
	deviceCatalogCache.expires = now.Add(10 * time.Minute)
	deviceCatalogCache.Unlock()
}

func fetchDevice(deviceID string, userRequested ...bool) (*models.DeviceSpecs, error) {
	if strings.TrimSpace(deviceID) == "" {
		return nil, fmt.Errorf("empty GSMArena device ID")
	}
	forceUser := len(userRequested) > 0 && userRequested[0]
	var cached *models.DeviceSpecs
	if cachedSpecs, found := repositories.GetDeviceSpecs(deviceID); found {
		cached = cachedSpecs
		if cached != nil && strings.TrimSpace(cached.Name) != "" {
			if !deviceSpecsNeedRefresh(cached, time.Now()) {
				if forceUser && deviceSpecsIsUnreleased(cached) {
				} else {
					return cached, nil
				}
			}
		}
	}
	shouldReturnCachedOnError := forceUser && cached != nil && deviceSpecsIsUnreleased(cached)

	var phoneDetails []models.DevicePhoneDetail

	if config.GSMArenaSpecsAPIURL != "" {
		apiSpecs, apiErr := fetchDeviceSpecsFromAPI(deviceID)
		if apiErr == nil && apiSpecs != nil && strings.TrimSpace(apiSpecs.Name) != "" && len(apiSpecs.PhoneDetails) > 0 {
			if err := repositories.SaveDeviceSpecs(deviceID, apiSpecs); err != nil {
				logrus.Errorf("Failed to cache GSMArena specifications for %s: %v", deviceID, err)
			}
			return apiSpecs, nil
		}
	}

	html, err := getDataFromURL(fmt.Sprintf(GSMArenaDeviceExtURL, deviceID))
	if err != nil {
		recordDeviceSpecsRefreshFailure(deviceID, cached, time.Now())
		if shouldReturnCachedOnError {
			return cached, nil
		}
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		recordDeviceSpecsRefreshFailure(deviceID, cached, time.Now())
		if shouldReturnCachedOnError {
			return cached, nil
		}
		return nil, fmt.Errorf("parse GSMArena device page: %w", err)
	}

	name := strings.TrimSpace(doc.Find("h1").First().Text())

	image, _ := doc.Find(".specs-photo-main img").First().Attr("src")
	if image == "" {
		image, _ = doc.Find(".specs-cp-pic-rating a img").Attr("src")
	}

	doc.Find("#specs-list table").Each(func(i int, table *goquery.Selection) {

		category := strings.TrimSpace(table.Find("th").First().Text())
		if category == "" {
			return
		}

		var specifications []models.DeviceSpecification

		table.Find("tr").Each(func(j int, row *goquery.Selection) {
			ttl := strings.TrimSpace(row.Find("td.ttl").Text())
			nfo := strings.TrimSpace(row.Find("td.nfo").Text())

			if ttl != "" && nfo != "" {
				specifications = append(specifications, models.DeviceSpecification{
					Attrs: ttl,
					Value: nfo,
				})
			}
		})

		if len(specifications) > 0 {
			phoneDetails = append(phoneDetails, models.DevicePhoneDetail{
				Category:       category,
				Specifications: specifications,
			})
		}
	})

	result := &models.DeviceSpecs{
		Name:         name,
		ImageURL:     image,
		URL:          fmt.Sprintf(GSMArenaBaseURL, fmt.Sprintf(GSMArenaDeviceExtURL, deviceID)),
		PhoneDetails: phoneDetails,
		UpdatedAt:    time.Now(),
	}
	if result.Name == "" || len(result.PhoneDetails) == 0 {
		recordDeviceSpecsRefreshFailure(deviceID, cached, time.Now())
		if shouldReturnCachedOnError {
			return cached, nil
		}
		return nil, fmt.Errorf("GSMArena returned no device specifications for %s", deviceID)
	}
	if err := repositories.SaveDeviceSpecs(deviceID, result); err != nil {
		logrus.Errorf("Failed to cache GSMArena specifications for %s: %v", deviceID, err)
	}
	return result, nil
}

var launchYearPattern = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)

func deviceSpecsNeedRefresh(specs *models.DeviceSpecs, now time.Time) bool {
	if specs == nil {
		return false
	}

	status := ""
	hasLaunchDate := false
	for _, section := range specs.PhoneDetails {
		if !strings.EqualFold(strings.TrimSpace(section.Category), "Launch") {
			continue
		}
		for _, specification := range section.Specifications {
			attribute := strings.ToLower(strings.TrimSpace(specification.Attrs))
			value := strings.TrimSpace(specification.Value)
			if attribute == "status" {
				status = strings.ToLower(value)
			}
			if (strings.Contains(attribute, "announced") || strings.Contains(attribute, "release") || strings.Contains(attribute, "launch")) && launchYearPattern.MatchString(value) {
				hasLaunchDate = true
			}
		}
	}

	if !hasLaunchDate && strings.Contains(status, "release") && launchYearPattern.MatchString(status) {
		hasLaunchDate = true
	}
	if !hasLaunchDate {
		return false
	}

	if strings.HasPrefix(status, "available") {
		if !specs.RetryAt.IsZero() {
			return !now.Before(specs.RetryAt)
		}
		return specs.UpdatedAt.IsZero() || !now.Before(specs.UpdatedAt.AddDate(1, 0, 0))
	}
	if strings.HasPrefix(status, "discontinued") || strings.HasPrefix(status, "cancelled") || strings.HasPrefix(status, "canceled") {
		return false
	}
	return true
}

func deviceSpecsIsUnreleased(specs *models.DeviceSpecs) bool {
	if specs == nil {
		return false
	}
	for _, section := range specs.PhoneDetails {
		if !strings.EqualFold(strings.TrimSpace(section.Category), "Launch") {
			continue
		}
		for _, specification := range section.Specifications {
			if strings.EqualFold(strings.TrimSpace(specification.Attrs), "Status") {
				status := strings.ToLower(strings.TrimSpace(specification.Value))
				return strings.HasPrefix(status, "rumored") || strings.HasPrefix(status, "coming soon")
			}
		}
	}
	return false
}

func recordDeviceSpecsRefreshFailure(deviceID string, cached *models.DeviceSpecs, now time.Time) {
	if cached == nil || !deviceSpecsStatusIsAvailable(cached) {
		return
	}

	updatedAt := now.AddDate(-1, 0, 3)
	var retryAt time.Time
	if !cached.RetryAt.IsZero() {
		updatedAt = now
	} else {
		retryAt = now.AddDate(0, 0, 3)
	}
	if err := repositories.UpdateDeviceSpecsRefreshFailure(deviceID, updatedAt, retryAt); err != nil {
		logrus.Errorf("Failed to record GSMArena specification refresh failure for %s: %v", deviceID, err)
		return
	}
	cached.UpdatedAt = updatedAt
	cached.RetryAt = retryAt
}

func deviceSpecsStatusIsAvailable(specs *models.DeviceSpecs) bool {
	for _, section := range specs.PhoneDetails {
		if !strings.EqualFold(strings.TrimSpace(section.Category), "Launch") {
			continue
		}
		for _, specification := range section.Specifications {
			if strings.EqualFold(strings.TrimSpace(specification.Attrs), "Status") {
				return strings.HasPrefix(strings.ToLower(strings.TrimSpace(specification.Value)), "available")
			}
		}
	}
	return false
}

func extractSpecifications(
	phone_details []models.DevicePhoneDetail,
	categoryName string,
	attrs []string,
) string {
	for _, phone_detail := range phone_details {

		if phone_detail.Category != categoryName {
			continue
		}

		if len(attrs) == 0 {
			var values []string
			for _, spec := range phone_detail.Specifications {
				if spec.Value != "" {
					values = append(values, spec.Value)
				}
			}
			return strings.Join(values, "\n")
		}

		var values []string

		for _, spec := range phone_detail.Specifications {
			for _, attr := range attrs {
				if spec.Attrs == attr && spec.Value != "" {
					values = append(values, spec.Value)
				}
			}
		}

		return strings.Join(values, "\n")
	}

	return ""
}

type formattedSpecField struct {
	category string
	attrs    []string
	label    string
	group    string
}

type formattedSpecSection struct {
	title  string
	fields []formattedSpecField
}

var formattedSpecSections = []formattedSpecSection{
	{title: "announced", fields: []formattedSpecField{
		{category: "Launch", attrs: []string{"Announced"}, label: "announced"},
		{category: "Launch", attrs: []string{"Status"}, label: "status"},
	}},
	{title: "network", fields: []formattedSpecField{
		{category: "Network", attrs: []string{"Technology", "Speed"}},
		{category: "Body", attrs: []string{"SIM"}},
	}},
	{title: "body", fields: []formattedSpecField{{category: "Body", attrs: []string{"Dimensions", "Weight"}}}},
	{title: "display", fields: []formattedSpecField{{category: "Display", attrs: []string{"Type", "Size", "Resolution", "Protection"}}}},
	{title: "platform", fields: []formattedSpecField{{category: "Platform", attrs: []string{"OS", "Chipset", "CPU", "GPU"}}}},
	{title: "memory", fields: []formattedSpecField{{category: "Memory", attrs: []string{"Internal", "RAM", "Card slot"}}}},
	{title: "cameras", fields: []formattedSpecField{
		{category: "Main Camera", attrs: []string{""}, group: "camera-rear"},
		{category: "Selfie camera", attrs: []string{""}, group: "camera-front"},
	}},
	{title: "sound", fields: []formattedSpecField{{category: "Sound", attrs: []string{"Loudspeaker", "3.5mm jack"}}}},
	{title: "comms", fields: []formattedSpecField{{category: "Comms", attrs: []string{"WLAN", "Bluetooth", "Positioning", "NFC", "Radio", "USB"}}}},
	{title: "battery", fields: []formattedSpecField{{category: "Battery", attrs: []string{"Type", "Charging", "Stand-by", "Talk time", "Music play"}}}},
	{title: "features", fields: []formattedSpecField{
		{category: "Features", attrs: []string{"Sensors", "Other"}},
		{category: "Our Tests", attrs: []string{"Performance"}, label: "performance"},
	}},
}

func findDeviceSpec(details []models.DevicePhoneDetail, category string, attrs []string) []models.DeviceSpecification {
	var found []models.DeviceSpecification
	for _, section := range details {
		if !strings.EqualFold(strings.TrimSpace(section.Category), category) {
			continue
		}
		for _, spec := range section.Specifications {
			if len(attrs) == 1 && attrs[0] == "" {
				if strings.TrimSpace(spec.Value) != "" && strings.TrimSpace(spec.Value) != "-" {
					found = append(found, spec)
				}
				continue
			}
			for _, attr := range attrs {
				if strings.EqualFold(strings.TrimSpace(spec.Attrs), attr) && strings.TrimSpace(spec.Value) != "" && strings.TrimSpace(spec.Value) != "-" {
					found = append(found, spec)
					break
				}
			}
		}
	}
	return found
}

func localizedSpecAttribute(attribute string, l func(string) string) string {
	if strings.EqualFold(strings.TrimSpace(attribute), "ram") {
		return l("gsmarena.phone-formatter.fields.internal")
	}
	keys := map[string]string{
		"technology": "technology", "speed": "speed", "sim": "sim",
		"dimensions": "dimensions", "weight": "weight", "type": "type", "size": "size",
		"internal": "internal", "card slot": "card-slot",
		"resolution": "resolution", "protection": "protection", "os": "os", "chipset": "chipset",
		"cpu": "cpu", "gpu": "gpu", "loudspeaker": "loudspeaker", "3.5mm jack": "jack",
		"wlan": "wifi", "bluetooth": "bluetooth", "positioning": "positioning", "nfc": "nfc",
		"radio": "radio", "usb": "usb", "charging": "charging", "stand-by": "standby",
		"talk time": "talk-time", "music play": "music-play", "sensors": "sensors", "other": "other",
		"features": "camera-features", "video": "video", "single": "camera-single",
		"dual": "camera-dual", "triple": "camera-triple", "quad": "camera-quad",
	}
	if key, ok := keys[strings.ToLower(strings.TrimSpace(attribute))]; ok {
		return l("gsmarena.phone-formatter.fields." + key)
	}
	return attribute
}

func parseSpecifications(phone_details []models.DevicePhoneDetail) ParsedSpecs {
	return ParsedSpecs{
		Status:       extractSpecifications(phone_details, "Launch", []string{"Status"}),
		Network:      extractSpecifications(phone_details, "Network", []string{"Technology"}),
		Dimensions:   extractSpecifications(phone_details, "Body", []string{"Dimensions"}),
		Weight:       extractSpecifications(phone_details, "Body", []string{"Weight"}),
		Jack:         extractSpecifications(phone_details, "Sound", []string{"3.5mm jack"}),
		USB:          extractSpecifications(phone_details, "Comms", []string{"USB"}),
		Sensors:      extractSpecifications(phone_details, "Features", []string{"Sensors"}),
		Battery:      extractSpecifications(phone_details, "Battery", []string{"Type"}),
		Charging:     extractSpecifications(phone_details, "Battery", []string{"Charging"}),
		Display:      extractSpecifications(phone_details, "Display", []string{"Type", "Size", "Resolution"}),
		Chipset:      extractSpecifications(phone_details, "Platform", []string{"Chipset", "CPU", "GPU"}),
		MainCamera:   extractSpecifications(phone_details, "Main Camera", nil),
		SelfieCamera: extractSpecifications(phone_details, "Selfie camera", nil),
		Memory:       extractSpecifications(phone_details, "Memory", []string{"Internal"}),
	}
}

func formatGSMarenaMessage(
	device *models.DeviceSpecs,
	l func(string) string,
) string {

	var b strings.Builder

	// Header
	b.WriteString(fmt.Sprintf(
		"<a href='%s'>\u2000</a>"+
			"<a href='%s'><b>%s</b></a>\n\n",
		device.ImageURL,
		device.URL,
		device.Name,
	))

	for _, section := range formattedSpecSections {
		var lines []string
		for _, field := range section.fields {
			specs := findDeviceSpec(device.PhoneDetails, field.category, field.attrs)
			if len(specs) > 0 && field.group != "" {
				if len(lines) > 0 {
					lines = append(lines, "")
				}
				lines = append(lines, fmt.Sprintf("<b>%s:</b>", l("gsmarena.phone-formatter.fields."+field.group)))
			}
			for _, spec := range specs {
				label := localizedSpecAttribute(spec.Attrs, l)
				if field.label != "" {
					label = l("gsmarena.phone-formatter.fields." + field.label)
				}
				lines = append(lines, fmt.Sprintf("• <b>%s:</b> <i>%s</i>", label, spec.Value))
			}
		}
		if len(lines) == 0 {
			continue
		}
		if section.title == "announced" {
			b.WriteString(strings.Join(lines, "\n") + "\n\n")
			continue
		}
		title := l("gsmarena.phone-formatter.categories." + section.title)
		emoji, category := "", title
		if split := strings.IndexByte(title, ' '); split > 0 {
			emoji, category = title[:split], title[split+1:]
		}
		b.WriteString(fmt.Sprintf("%s <u><b>%s</b></u>:\n%s\n\n", emoji, category, strings.Join(lines, "\n")))
	}

	return b.String()
}

func formatDeviceName(name string) string {
	return strings.Join(strings.Fields(name), " ")
}

func GSMarenaCreateKeyboard(
	search []GSMArenaDeviceSearchResult,
	userID int,
	searchID string,
	page int,
) *telego.InlineKeyboardMarkup {
	total := len(search)
	if total == 0 {
		return &telego.InlineKeyboardMarkup{}
	}

	totalPages := (total + devicesPerPage - 1) / devicesPerPage
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}

	start := (page - 1) * devicesPerPage
	end := start + devicesPerPage
	if end > total {
		end = total
	}

	var rows [][]telego.InlineKeyboardButton
	var row []telego.InlineKeyboardButton

	for _, device := range search[start:end] {
		btn := telegoutil.InlineKeyboardButton(
			formatDeviceName(device.Name),
		).WithCallbackData(
			fmt.Sprintf("d|%s|%d|%s", device.ID, userID, searchID),
		)

		row = append(row, btn)
		if len(row) == 2 {
			rows = append(rows, row)
			row = []telego.InlineKeyboardButton{}
		}
	}

	if len(row) > 0 {
		rows = append(rows, row)
	}
	if totalPages > 1 {
		callbackPattern := fmt.Sprintf("gsm_page|{number}|%d|%s", userID, searchID)

		pagination := telegram.KeyboardPaginate(
			totalPages,
			page,
			callbackPattern,
		)

		rows = append(rows, pagination...)
	}

	return &telego.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}
}

func fetchDeviceSpecsFromAPI(deviceID string) (*models.DeviceSpecs, error) {
	base := strings.TrimRight(config.GSMArenaSpecsAPIURL, "/")
	apiURL := base + "/" + deviceID

	httpClient := rapidhttp.GetHTTPClient()
	resp, err := rapidhttp.Request(httpClient, rapidhttp.HTTPStruct{
		Method:  http.MethodGet,
		URL:     apiURL,
		Headers: GSMArenaHeaders,
	})
	if err != nil {
		return nil, fmt.Errorf("api request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("api returned status %d", resp.StatusCode)
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("api read body failed: %w", err)
	}
	if len(bodyBytes) == 0 {
		return nil, fmt.Errorf("api returned empty body")
	}

	var jsonResp map[string]interface{}
	if jsonErr := json.Unmarshal(bodyBytes, &jsonResp); jsonErr == nil {
		if specs := parseAPISpecsJSON(jsonResp, deviceID); specs != nil {
			return specs, nil
		}
	}

	if specs := parseAPISpecsHTML(string(bodyBytes), deviceID); specs != nil {
		return specs, nil
	}

	return nil, fmt.Errorf("api payload could not be parsed for %s", deviceID)
}

func parseAPISpecsJSON(envelope map[string]interface{}, deviceID string) *models.DeviceSpecs {
	dataRaw, ok := envelope["data"]
	if !ok {
		return nil
	}
	data, ok := dataRaw.(map[string]interface{})
	if !ok {
		return nil
	}

	brand := ""
	if v, ok := data["brand"]; ok && v != nil {
		brand = strings.TrimSpace(fmt.Sprintf("%v", v))
	}
	model := ""
	if v, ok := data["model"]; ok && v != nil {
		model = strings.TrimSpace(fmt.Sprintf("%v", v))
	}
	name := model
	if brand != "" && model != "" {
		name = brand + " " + model
	} else if brand != "" {
		name = brand
	} else if model != "" {
		name = model
	}

	image := ""
	if v, ok := data["imageUrl"]; ok && v != nil {
		image = strings.TrimSpace(fmt.Sprintf("%v", v))
	}

	var details []models.DevicePhoneDetail

	rootFields := map[string]string{
		"release_date": "Release date",
		"dimensions":   "Dimensions",
		"os":           "OS",
		"storage":      "Storage",
	}
	var rootSpecs []models.DeviceSpecification
	for key, label := range rootFields {
		if v, ok := data[key]; ok && v != nil {
			val := stripHTML(fmt.Sprintf("%v", v))
			if val != "" {
				rootSpecs = append(rootSpecs, models.DeviceSpecification{
					Attrs:  label,
					Value:  val,
				})
			}
		}
	}
	if len(rootSpecs) > 0 {
		details = append(details, models.DevicePhoneDetail{
			Category:       "Launch",
			Specifications: rootSpecs,
		})
	}

	if specsRaw, ok := data["specifications"]; ok {
		specsMap, ok := specsRaw.(map[string]interface{})
		if ok {
			for category, catRaw := range specsMap {
				cat := strings.TrimSpace(category)
				if cat == "" {
					continue
				}
				catMap, ok := catRaw.(map[string]interface{})
				if !ok {
					continue
				}
				var specs []models.DeviceSpecification
				for attr, val := range catMap {
					if val == nil {
						continue
					}
					cleanVal := stripHTML(fmt.Sprintf("%v", val))
					if cleanVal == "" {
						continue
					}
					specs = append(specs, models.DeviceSpecification{
						Attrs:  strings.TrimSpace(attr),
						Value:  cleanVal,
					})
				}
				if len(specs) > 0 {
					details = append(details, models.DevicePhoneDetail{
						Category:       cat,
						Specifications: specs,
					})
				}
			}
		}
	}

	if name == "" && len(details) == 0 {
		return nil
	}

	return &models.DeviceSpecs{
		Name:         name,
		ImageURL:     image,
		URL:          fmt.Sprintf(GSMArenaBaseURL, fmt.Sprintf(GSMArenaDeviceExtURL, deviceID)),
		PhoneDetails: details,
		UpdatedAt:    time.Now(),
	}
}

func stripHTML(s string) string {
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	s = strings.ReplaceAll(s, "&quot;", "\"")
	s = strings.ReplaceAll(s, "&#39;", "'")
	s = strings.ReplaceAll(s, "&nbsp;", " ")
	s = regexp.MustCompile(`(?i)</?sup\b[^>]*>`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	return s
}

func parseAPISpecsHTML(html string, deviceID string) *models.DeviceSpecs {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil
	}

	name := strings.TrimSpace(doc.Find("h1").First().Text())
	if name == "" {
		name = strings.TrimSpace(doc.Find("title").First().Text())
	}

	image, _ := doc.Find("img").First().Attr("src")
	if image == "" {
		image, _ = doc.Find(".specs-photo-main img").First().Attr("src")
	}
	if strings.HasPrefix(image, "//") {
		image = "https:" + image
	} else if strings.HasPrefix(image, "/") {
		image = "https://www.gsmarena.com" + image
	}

	var details []models.DevicePhoneDetail
	doc.Find("table").Each(func(i int, table *goquery.Selection) {
		category := strings.TrimSpace(table.Find("th, caption").First().Text())
		if category == "" {
			category = "Specifications"
		}
		var specs []models.DeviceSpecification
		table.Find("tr").Each(func(j int, row *goquery.Selection) {
			attr := strings.TrimSpace(row.Find("td.ttl, th, td:first-child").First().Text())
			val := strings.TrimSpace(row.Find("td.nfo, td:last-child").Last().Text())
			if attr == "" || val == "" {
				return
			}
			specs = append(specs, models.DeviceSpecification{
				Attrs:  attr,
				Value:  val,
			})
		})
		if len(specs) > 0 {
			details = append(details, models.DevicePhoneDetail{
				Category:       category,
				Specifications: specs,
			})
		}
	})

	if name == "" && len(details) == 0 {
		return nil
	}

	return &models.DeviceSpecs{
		Name:         name,
		ImageURL:     image,
		URL:          fmt.Sprintf(GSMArenaBaseURL, fmt.Sprintf(GSMArenaDeviceExtURL, deviceID)),
		PhoneDetails: details,
		UpdatedAt:    time.Now(),
	}
}
