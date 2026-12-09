package lb

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/modules/listenbrainz/set"
	"regexp"
	"strings"
)

// ListenBrainzTrackInformations mirrors just the fields the now-playing card
// and the recent-tracks list need. Unlike Last.fm, ListenBrainz exposes no
// per-track playcount or loved/feedback state through a plain, keyless GET,
// so the card simply doesn't render those rows for this service.
type ListenBrainzTrackInformations struct {
	Artist string
	Track  string
	Image  string
	Now    bool
}

type mbidMapping struct {
	CAAID          int64  `json:"caa_id"`
	CAAReleaseMBID string `json:"caa_release_mbid"`
}

type additionalInfo struct {
	OriginURL string `json:"origin_url"`
}

type trackMetadata struct {
	ArtistName     string         `json:"artist_name"`
	TrackName      string         `json:"track_name"`
	MBIDMapping    *mbidMapping   `json:"mbid_mapping"`
	AdditionalInfo additionalInfo `json:"additional_info"`
}

type listen struct {
	TrackMetadata trackMetadata `json:"track_metadata"`
}

type listensResponse struct {
	Payload struct {
		Listens []listen `json:"listens"`
	} `json:"payload"`
}

// coverArtURL builds a Cover Art Archive URL from a resolved mbid_mapping, or
// "" when ListenBrainz couldn't resolve this listen against MusicBrainz (very
// common for listens imported from streaming services without MBIDs). This is
// the cheapest option — the data already came back on the listen itself, no
// extra request — so it's tried first.
func coverArtURL(m *mbidMapping) string {
	if m == nil || m.CAAID == 0 || m.CAAReleaseMBID == "" {
		return ""
	}
	return fmt.Sprintf("https://coverartarchive.org/release/%s/%d-250.jpg", m.CAAReleaseMBID, m.CAAID)
}

// deezerSearchResponse is the (trimmed) shape of https://api.deezer.com/search.
type deezerSearchResponse struct {
	Data []struct {
		Title  string `json:"title"`
		Artist struct {
			Name string `json:"name"`
		} `json:"artist"`
		Album struct {
			CoverBig string `json:"cover_big"` // 500x500 square cover, no letterboxing
		} `json:"album"`
	} `json:"data"`
}

// normalizeForMatch lowercases and trims s so two title/artist strings coming
// from different catalogs (ListenBrainz's scrobble vs. Deezer's/iTunes's own
// metadata) can be compared loosely instead of byte-for-byte.
func normalizeForMatch(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// looseContains reports whether a and b overlap enough to call them the same
// title/artist: equal, or one contains the other (handles "Tabuleiro" vs.
// "Tabuleiro (Ao Vivo)", or a single-artist Deezer/iTunes credit like
// "Supernova" vs. a multi-artist ListenBrainz scrobble like "Supernova Ent,
// Veigh, NandaTsunami e Ghard"). Guards against a single short common word
// matching everything by requiring at least 3 characters.
func looseContains(a, b string) bool {
	a, b = normalizeForMatch(a), normalizeForMatch(b)
	if a == "" || b == "" {
		return false
	}
	if len(a) < 3 || len(b) < 3 {
		return a == b
	}
	return a == b || strings.Contains(a, b) || strings.Contains(b, a)
}

// deezerCoverURL looks up artist+track on Deezer's public, keyless search API
// and returns the matched release's square cover art, or "" on no match/error.
// This is the fallback for listens MusicBrainz has no mapping for — in
// practice most of the Brazilian funk/trap catalog YTM scrobbles, which
// Deezer's catalog covers far better than MusicBrainz does.
//
// Deliberately a *plain* keyword query (just "track artist"), not Deezer's
// advanced artist:"..."/track:"..." field filters: those filters are flaky on
// a lot of this catalog (e.g. they 0-match even an exact track: filter the
// unfiltered search finds fine) and fail outright on multi-artist scrobble
// strings like "Supernova Ent, Veigh, NandaTsunami e Ghard" where Deezer only
// credits the track to "Supernova". The plain search's relevance ranking
// handles both fine; looseContains below rejects results that drifted onto an
// unrelated song.
func deezerCoverURL(httpClient *http.Client, artist, track string) string {
	if artist == "" || track == "" {
		return ""
	}
	r, err := rapidhttp.Request(httpClient, rapidhttp.HTTPStruct{
		Method: "GET",
		URL:    "https://api.deezer.com/search",
		GETParams: &rapidhttp.HTTPGetStruct{
			Params: map[string]string{"q": track + " " + artist, "limit": "5"},
		},
	})
	if err != nil || r.StatusCode != 200 {
		return ""
	}
	defer r.Body.Close()

	var out deezerSearchResponse
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
		return ""
	}
	for _, d := range out.Data {
		if looseContains(d.Title, track) && looseContains(d.Artist.Name, artist) {
			return d.Album.CoverBig
		}
	}
	return ""
}

// itunesSearchResponse is the (trimmed) shape of
// https://itunes.apple.com/search?entity=song.
type itunesSearchResponse struct {
	Results []struct {
		ArtistName    string `json:"artistName"`
		TrackName     string `json:"trackName"`
		ArtworkURL100 string `json:"artworkUrl100"` // 100x100, upsized below
	} `json:"results"`
}

// itunesArtworkSizeRe matches the "100x100bb" resolution segment iTunes
// Search API artwork URLs always end with, so it can be swapped for a bigger
// size (iTunes serves whatever resolution is asked for in that segment).
var itunesArtworkSizeRe = regexp.MustCompile(`\d+x\d+bb(?:-\d+)?\.(jpg|png)$`)

// itunesCoverURL looks up artist+track on Apple's public, keyless iTunes
// Search API and returns the matched track's square artwork at 600x600, or ""
// on no match/error. Second fallback, after Deezer: Apple's catalog is
// comparably broad for Western pop but noticeably thinner for Brazilian
// funk/trap, so this mostly catches what Deezer's search missed rather than
// being the primary source.
func itunesCoverURL(httpClient *http.Client, artist, track string) string {
	if artist == "" || track == "" {
		return ""
	}
	r, err := rapidhttp.Request(httpClient, rapidhttp.HTTPStruct{
		Method: "GET",
		URL:    "https://itunes.apple.com/search",
		GETParams: &rapidhttp.HTTPGetStruct{
			Params: map[string]string{"term": track + " " + artist, "entity": "song", "limit": "5"},
		},
	})
	if err != nil || r.StatusCode != 200 {
		return ""
	}
	defer r.Body.Close()

	var out itunesSearchResponse
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
		return ""
	}
	for _, res := range out.Results {
		if res.ArtworkURL100 == "" {
			continue
		}
		if looseContains(res.TrackName, track) && looseContains(res.ArtistName, artist) {
			return itunesArtworkSizeRe.ReplaceAllString(res.ArtworkURL100, "600x600bb.$1")
		}
	}
	return ""
}

// youtubeVideoIDRe matches an 11-char YouTube video ID out of any watch URL
// shape ListenBrainz's YTM/YouTube scrobblers submit as origin_url:
// https://music.youtube.com/watch?v=ID, https://www.youtube.com/watch?v=ID,
// https://youtu.be/ID.
var youtubeVideoIDRe = regexp.MustCompile(`(?:[?&]v=|youtu\.be/)([\w-]{11})`)

// youtubeThumbnail returns the video's thumbnail URL when originURL looks
// like a YouTube/YouTube Music watch link, "" otherwise. Last-resort fallback
// only: YTM thumbnails are 16:9 with ugly letterboxing on the now-playing card,
// so this only runs when neither MusicBrainz, Deezer, nor iTunes have the
// release.
func youtubeThumbnail(originURL string) string {
	m := youtubeVideoIDRe.FindStringSubmatch(originURL)
	if len(m) < 2 {
		return ""
	}
	return "https://img.youtube.com/vi/" + m[1] + "/hqdefault.jpg"
}

// resolveImage tries, in order of cost: the mbid_mapping ListenBrainz already
// resolved, a Deezer search, an iTunes search, and finally the source
// YouTube video's thumbnail.
func resolveImage(httpClient *http.Client, t trackMetadata) string {
	if img := coverArtURL(t.MBIDMapping); img != "" {
		return img
	}
	if img := deezerCoverURL(httpClient, t.ArtistName, t.TrackName); img != "" {
		return img
	}
	if img := itunesCoverURL(httpClient, t.ArtistName, t.TrackName); img != "" {
		return img
	}
	return youtubeThumbnail(t.AdditionalInfo.OriginURL)
}

func toTrackInfo(httpClient *http.Client, l listen, now bool) ListenBrainzTrackInformations {
	return ListenBrainzTrackInformations{
		Artist: l.TrackMetadata.ArtistName,
		Track:  l.TrackMetadata.TrackName,
		Image:  resolveImage(httpClient, l.TrackMetadata),
		Now:    now,
	}
}

// fetchListens is the shared GET for both /playing-now and /listens: both
// return the same listensResponse shape (JSON Documentation — Fetching listen
// JSON). statusCode lets callers tell "user not found" (404) apart from "no
// listens yet" (200, empty payload).
func fetchListens(httpClient *http.Client, path string) (listensResponse, int, error) {
	var out listensResponse
	r, err := rapidhttp.Request(httpClient, rapidhttp.HTTPStruct{
		Method:  "GET",
		URL:     set.ListenBrainzAPIURL + path,
		Headers: map[string]string{"User-Agent": set.UserAgent},
	})
	if err != nil {
		return out, 0, fmt.Errorf("failed to reach ListenBrainz.")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return out, r.StatusCode, nil
	}
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
		return out, r.StatusCode, fmt.Errorf("failed to decode ListenBrainz response.")
	}
	return out, r.StatusCode, nil
}

// getRecentEntries returns up to `limit` tracks for username, most recent
// first. When the user is currently listening to something, that track is
// entry 0 with Now=true (ListenBrainz keeps "playing now" separate from
// historical listens, so this stitches the two together to mirror Last.fm's
// combined recenttracks list).
func getRecentEntries(httpClient *http.Client, username string, limit int) ([]ListenBrainzTrackInformations, error) {
	escaped := url.PathEscape(username)

	nowResp, status, err := fetchListens(httpClient, "user/"+escaped+"/playing-now")
	if err != nil {
		return nil, err
	}
	if status == 404 {
		return nil, fmt.Errorf("invalid username.")
	}

	out := make([]ListenBrainzTrackInformations, 0, limit)
	if status == 200 && len(nowResp.Payload.Listens) > 0 {
		out = append(out, toTrackInfo(httpClient, nowResp.Payload.Listens[0], true))
	}

	if remaining := limit - len(out); remaining > 0 {
		recentResp, status, err := fetchListens(httpClient, fmt.Sprintf("user/%s/listens?count=%d", escaped, remaining))
		if err != nil {
			return nil, err
		}
		if status == 404 {
			return nil, fmt.Errorf("invalid username.")
		}
		for _, l := range recentResp.Payload.Listens {
			out = append(out, toTrackInfo(httpClient, l, false))
		}
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("no listens found.")
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// getTrack returns the current (or, failing that, the most recent) listen —
// the single entry /lb and /listenbrainz show.
func getTrack(httpClient *http.Client, username string) (ListenBrainzTrackInformations, error) {
	entries, err := getRecentEntries(httpClient, username, 1)
	if err != nil {
		return ListenBrainzTrackInformations{}, err
	}
	return entries[0], nil
}

func getListeningText(trackInfo ListenBrainzTrackInformations, l func(string) string) string {
	textKey := "listenbrainz.nowplaying.was-listening"
	if trackInfo.Now {
		textKey = "listenbrainz.nowplaying.is-listening"
	}
	return fmt.Sprintf("%s.", l(textKey))
}
