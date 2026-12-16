package lb

import (
	"fmt"
	"net/http"
	"pymouse/pymouse/helpers/experiments"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Values of the experiments.ListenBrainzForceCoverProvider experiment.
const (
	coverProviderAuto            = 0 // default chain: CAA -> Deezer -> iTunes -> YouTube
	coverProviderCoverArtArchive = 1
	coverProviderDeezer          = 2
	coverProviderITunes          = 3
	coverProviderYouTube         = 4
)

// forcedSearchLimit is how many results are fetched when a provider is forced,
// so the best match can be picked instead of the first loose one.
const forcedSearchLimit = 25

// coverCandidate is one search result from Deezer or iTunes.
type coverCandidate struct {
	title, artist, cover string
}

// bestCoverMatch picks the result whose title and artist are closest to the
// listen's. Both the title and the artist must match; when no result does,
// it returns "" instead of a cover from a different song.
func bestCoverMatch(candidates []coverCandidate, artist, track string) string {
	best, bestScore := "", 0
	for _, c := range candidates {
		ts := titleMatchScore(c.title, track)
		as := artistMatchScore(c.artist, artist)
		if ts == 0 || as == 0 {
			continue
		}
		// Title closeness weighs more than artist closeness; on a tie the
		// provider's own relevance order (earlier result) wins.
		if score := ts*10 + as; score > bestScore {
			best, bestScore = c.cover, score
		}
	}
	return best
}

var (
	bracketsRe  = regexp.MustCompile(`\([^)]*\)|\[[^\]]*\]`)
	dashSuffix  = regexp.MustCompile(`\s+-\s+.*$`)
	featRe      = regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|featuring|with)\s+.*$`)
	artistSepRe = regexp.MustCompile(`(?i)\s*(?:,|&|;|/|\+|\s+x\s+|\s+e\s+|\s+and\s+|\s+feat\.?\s+|\s+ft\.?\s+|\s+featuring\s+|\s+with\s+)\s*`)
)

// normalizeStrict lowercases, removes accents and turns punctuation into
// spaces, so "Não É Nada" and "nao e nada!" compare equal.
func normalizeStrict(s string) string {
	var b strings.Builder
	space := false
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			space = false
		default:
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
				space = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// baseTitle drops version decorations: "(Ao Vivo)", "[Remastered]",
// " - Radio Edit", " feat. X".
func baseTitle(s string) string {
	s = bracketsRe.ReplaceAllString(s, " ")
	s = dashSuffix.ReplaceAllString(s, "")
	s = featRe.ReplaceAllString(s, "")
	return normalizeStrict(s)
}

// titleMatchScore: 3 = same title, 2 = same title without decorations,
// 1 = one base title contains the other, 0 = different song.
func titleMatchScore(candidate, want string) int {
	c, w := normalizeStrict(candidate), normalizeStrict(want)
	if c == "" || w == "" {
		return 0
	}
	if c == w {
		return 3
	}
	cb, wb := baseTitle(candidate), baseTitle(want)
	if cb != "" && cb == wb {
		return 2
	}
	if len(cb) >= 3 && len(wb) >= 3 && (containsWords(cb, wb) || containsWords(wb, cb)) {
		return 1
	}
	return 0
}

// artistMatchScore: 3 = same artist credit, 2 = they share an artist,
// 1 = an artist name contains the other, 0 = different artist.
func artistMatchScore(candidate, want string) int {
	c, w := normalizeStrict(candidate), normalizeStrict(want)
	if c == "" || w == "" {
		return 0
	}
	if c == w {
		return 3
	}
	cs, ws := splitArtists(candidate), splitArtists(want)
	score := 0
	for _, a := range cs {
		for _, b := range ws {
			switch {
			case a == b:
				return 2
			case len(a) >= 3 && len(b) >= 3 && (containsWords(a, b) || containsWords(b, a)):
				score = 1
			}
		}
	}
	return score
}

func splitArtists(s string) []string {
	var out []string
	for _, part := range artistSepRe.Split(s, -1) {
		if n := normalizeStrict(part); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// containsWords reports whether needle appears in haystack as whole words,
// so "ana" does not match "banana".
func containsWords(haystack, needle string) bool {
	return strings.Contains(" "+haystack+" ", " "+needle+" ")
}

// coverPrefs is how one user's covers are resolved, from their experiments.
type coverPrefs struct {
	provider   int  // ListenBrainzForceCoverProvider value (0 = default chain)
	soundMatch bool // ListenBrainzSoundMatch
	trace      bool // CoverProviderVisible: report every provider's status
}

func coverPrefsFor(userID int64) coverPrefs {
	return coverPrefs{
		provider:   experiments.Value(userID, experiments.ListenBrainzForceCoverProvider),
		soundMatch: experiments.Enabled(userID, experiments.ListenBrainzSoundMatch),
		trace:      experiments.Enabled(userID, experiments.CoverProviderVisible),
	}
}

// soundMatchProviders lists the searchable providers the relaxed search may
// use: both for the default chain, only the forced one when Deezer or iTunes
// is forced, and none for Cover Art Archive / YouTube (they cannot be
// searched by title).
func soundMatchProviders(provider int) []int {
	switch provider {
	case coverProviderAuto:
		return []int{coverProviderDeezer, coverProviderITunes}
	case coverProviderDeezer, coverProviderITunes:
		return []int{provider}
	}
	return nil
}

// soundMatchITunesCountry is the iTunes store the relaxed search uses.
const soundMatchITunesCountry = "BR"

// soundMatchMaxArtists caps how many of the listen's artists get their own
// search query (each query is one HTTP request).
const soundMatchMaxArtists = 3

// soundMatchCacheTTL keeps relaxed search results (including misses) so
// re-rendering the same card does not repeat the requests.
const soundMatchCacheTTL = 6 * time.Hour

type soundMatchEntry struct {
	cover, state string
	expires      time.Time
}

var soundMatchCache sync.Map // string -> soundMatchEntry

// soundMatchSearch is the relaxed search on one provider, for listens the
// normal search could not find, e.g. "Ela Quer Um Gangster (G Life)" credited
// to six artists: a query with the full title and every artist finds nothing.
//
// It searches the title without version tags ("(G Life)", "[Remix]",
// " - Ao Vivo", " feat. X"), first together with each of the first artists and
// then alone, and accepts a result only when:
//   - its title without version tags is the same as the listen's, and
//   - enough artists are shared: 2 when both credits list 2+ artists,
//     otherwise 1.
//
// Among accepted results the closest title wins, then the most shared artists.
// It returns the cover ("" when none) and the provider state.
func soundMatchSearch(httpClient *http.Client, t trackMetadata, provider int) (string, string) {
	if strings.TrimSpace(t.TrackName) == "" {
		return "", stateNoResults
	}
	cacheKey := fmt.Sprint(provider, "|", t.ArtistName, "|", t.TrackName)
	if v, ok := soundMatchCache.Load(cacheKey); ok {
		if e := v.(soundMatchEntry); time.Now().Before(e.expires) {
			return e.cover, e.state
		}
		soundMatchCache.Delete(cacheKey)
	}

	title := strippedTitle(t.TrackName)
	if title == "" {
		title = t.TrackName
	}
	artists := rawArtists(t.ArtistName)
	if len(artists) > soundMatchMaxArtists {
		artists = artists[:soundMatchMaxArtists]
	}
	queries := append(artists, "") // "" = title only

	cover, state := "", stateNoResults
	errors := 0
	for _, artist := range queries {
		var (
			candidates []coverCandidate
			err        error
		)
		switch provider {
		case coverProviderDeezer:
			candidates, err = deezerSearch(httpClient, artist, title, forcedSearchLimit)
		case coverProviderITunes:
			// The Brazilian store carries far more of the funk/trap catalog
			// these listens come from, plus most international releases.
			candidates, err = itunesSearch(httpClient, artist, title, forcedSearchLimit, soundMatchITunesCountry)
		}
		if err != nil {
			errors++
			continue
		}
		if len(candidates) > 0 {
			state = stateNoMatch
		}
		if cover = bestSoundMatch(candidates, t.ArtistName, t.TrackName); cover != "" {
			state = stateFound
			break
		}
	}
	if errors == len(queries) {
		// Every request failed: do not cache, try again next time.
		return "", stateError
	}
	soundMatchCache.Store(cacheKey, soundMatchEntry{cover: cover, state: state, expires: time.Now().Add(soundMatchCacheTTL)})
	return cover, state
}

func bestSoundMatch(candidates []coverCandidate, artist, track string) string {
	want := splitArtists(artist)
	best, bestScore := "", 0
	for _, c := range candidates {
		ts := titleMatchScore(c.title, track)
		if ts < 2 { // the base titles must be the same, not just overlap
			continue
		}
		have := append(splitArtists(c.artist), featuredArtists(c.title)...)
		shared := sharedArtists(have, want)
		need := 2
		if len(have) < need {
			need = len(have)
		}
		if len(want) < need {
			need = len(want)
		}
		if need == 0 || shared < need {
			continue
		}
		if score := ts*10 + shared; score > bestScore {
			best, bestScore = c.cover, score
		}
	}
	return best
}

// sharedArtists counts the artists of a that also appear in b (same name
// after normalization).
func sharedArtists(a, b []string) int {
	n := 0
	for _, x := range a {
		for _, y := range b {
			if x == y {
				n++
				break
			}
		}
	}
	return n
}

// featuredArtistsRe finds the guests iTunes/Deezer put in the title:
// "Song (feat. A, B & C)", "Song [ft. A]", "Song feat. A". "with" only counts
// inside brackets ("Song (with A)") — unlike feat./ft./featuring, it's an
// ordinary English word, so a bare "\s+with" would also match titles like
// "Alone With You" that aren't crediting anyone.
var featuredArtistsRe = regexp.MustCompile(`(?i)(?:(?:\(|\[|\s)(?:feat\.?|ft\.?|featuring)|(?:\(|\[)with)\s+([^)\]]+)`)

// featuredArtists returns the normalized guest artists credited in a title.
func featuredArtists(title string) []string {
	var out []string
	for _, m := range featuredArtistsRe.FindAllStringSubmatch(title, -1) {
		out = append(out, splitArtists(m[1])...)
	}
	return out
}

// strippedTitle removes version tags from a title, keeping its original
// spelling for the search query.
func strippedTitle(s string) string {
	s = bracketsRe.ReplaceAllString(s, " ")
	s = dashSuffix.ReplaceAllString(s, "")
	s = featRe.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}

// rawArtists splits an artist credit keeping the original spelling.
func rawArtists(s string) []string {
	var out []string
	for _, part := range artistSepRe.Split(s, -1) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
