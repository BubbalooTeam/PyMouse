package lb

import (
	"net/http"
)

// States reported for each cover provider on the watermark.
const (
	stateFound      = "found"
	stateNoMatch    = "no match"   // results came back, none is this song
	stateNoResults  = "no results" // the search returned nothing
	stateError      = "error"      // the request failed
	stateNoMBID     = "no MBID"    // the listen has no MusicBrainz release
	stateNotYouTube = "not a YouTube listen"
)

// normalSearchLimit is how many results the default chain fetches.
const normalSearchLimit = 5

var providerNames = map[int]string{
	coverProviderCoverArtArchive: "Cover Art Archive",
	coverProviderDeezer:          "Deezer",
	coverProviderITunes:          "iTunes",
	coverProviderYouTube:         "YouTube",
}

// coverStep is one lookup: a provider, normal or through sound match.
type coverStep struct {
	provider   int
	soundMatch bool
}

func (s coverStep) name() string {
	if s.soundMatch {
		return "Sound match (" + providerNames[s.provider] + ")"
	}
	return providerNames[s.provider]
}

type coverResult struct {
	cover, state string
}

// coverResolver finds a listen's cover art and remembers what each provider
// returned, so the watermark can show it.
type coverResolver struct {
	httpClient *http.Client
	t          trackMetadata
	prefs      coverPrefs
	results    map[coverStep]coverResult
	tried      []coverStep // in the order they were used to pick the cover
}

func newCoverResolver(httpClient *http.Client, t trackMetadata, prefs coverPrefs) *coverResolver {
	return &coverResolver{httpClient: httpClient, t: t, prefs: prefs, results: map[coverStep]coverResult{}}
}

// resolve picks the cover:
//
//   - default chain: Cover Art Archive -> Deezer -> iTunes -> sound match
//     (Deezer, iTunes) -> YouTube thumbnail;
//   - forced provider (experiment ListenBrainzForceCoverProvider): only that
//     provider, then sound match on it when it is Deezer or iTunes.
//
// "" means the placeholder. soundMatched tells whether sound match found it.
func (r *coverResolver) resolve() (img string, soundMatched bool) {
	var steps []coverStep
	if r.prefs.provider != coverProviderAuto {
		steps = append(steps, coverStep{provider: r.prefs.provider})
		if r.prefs.soundMatch {
			for _, p := range soundMatchProviders(r.prefs.provider) {
				steps = append(steps, coverStep{provider: p, soundMatch: true})
			}
		}
	} else {
		steps = append(steps,
			coverStep{provider: coverProviderCoverArtArchive},
			coverStep{provider: coverProviderDeezer},
			coverStep{provider: coverProviderITunes},
		)
		if r.prefs.soundMatch {
			for _, p := range soundMatchProviders(coverProviderAuto) {
				steps = append(steps, coverStep{provider: p, soundMatch: true})
			}
		}
		steps = append(steps, coverStep{provider: coverProviderYouTube})
	}
	for _, step := range steps {
		r.tried = append(r.tried, step)
		if res := r.lookup(step); res.cover != "" {
			return res.cover, step.soundMatch
		}
	}
	return "", false
}

// lookup runs one step, once.
func (r *coverResolver) lookup(step coverStep) coverResult {
	if res, ok := r.results[step]; ok {
		return res
	}
	var res coverResult
	if step.soundMatch {
		res.cover, res.state = soundMatchSearch(r.httpClient, r.t, step.provider)
	} else {
		res = r.lookupProvider(step.provider)
	}
	r.results[step] = res
	return res
}

func (r *coverResolver) lookupProvider(provider int) coverResult {
	t := r.t
	switch provider {
	case coverProviderCoverArtArchive:
		if img := coverArtURL(t.MBIDMapping); img != "" {
			return coverResult{img, stateFound}
		}
		return coverResult{"", stateNoMBID}
	case coverProviderYouTube:
		if img := youtubeThumbnail(t.AdditionalInfo.OriginURL); img != "" {
			return coverResult{img, stateFound}
		}
		return coverResult{"", stateNotYouTube}
	}

	// Deezer / iTunes. The forced provider picks the closest of more results;
	// the default chain keeps the first loose match of a few.
	forced := provider == r.prefs.provider
	limit := normalSearchLimit
	if forced {
		limit = forcedSearchLimit
	}
	if t.ArtistName == "" && !forced {
		return coverResult{"", stateNoResults}
	}
	var (
		candidates []coverCandidate
		err        error
	)
	if provider == coverProviderDeezer {
		candidates, err = deezerSearch(r.httpClient, t.ArtistName, t.TrackName, limit)
	} else {
		candidates, err = itunesSearch(r.httpClient, t.ArtistName, t.TrackName, limit, "")
	}
	switch {
	case err != nil:
		return coverResult{"", stateError}
	case len(candidates) == 0:
		return coverResult{"", stateNoResults}
	}
	var img string
	if forced {
		img = bestCoverMatch(candidates, t.ArtistName, t.TrackName)
	} else {
		img = firstLooseMatch(candidates, t.ArtistName, t.TrackName)
	}
	if img == "" {
		return coverResult{"", stateNoMatch}
	}
	return coverResult{img, stateFound}
}

// firstLooseMatch is the default chain's matcher: the first result whose
// title and artist loosely contain the listen's (see looseContains).
func firstLooseMatch(candidates []coverCandidate, artist, track string) string {
	for _, c := range candidates {
		if looseContains(c.title, track) && looseContains(c.artist, artist) {
			return c.cover
		}
	}
	return ""
}

// statusLines describes the providers for the watermark:
//
//   - placeholder (img == ""): every step that was tried, with its state,
//     e.g. "Deezer: no results", "Sound match (Deezer): no match";
//   - a cover was found: whether each provider has the song's cover
//     ("Deezer: yes"), counting sound match too when it is on. Providers that
//     were not needed are looked up now, so this costs extra requests; it only
//     runs for users with the watermark on.
func (r *coverResolver) statusLines(img string) []string {
	var lines []string
	if img == "" {
		for _, step := range r.tried {
			lines = append(lines, step.name()+": "+r.results[step].state)
		}
		return lines
	}
	for _, p := range []int{coverProviderCoverArtArchive, coverProviderDeezer, coverProviderITunes, coverProviderYouTube} {
		has := r.lookup(coverStep{provider: p}).cover != ""
		if !has && r.prefs.soundMatch && len(soundMatchProviders(p)) > 0 {
			has = r.lookup(coverStep{provider: p, soundMatch: true}).cover != ""
		}
		answer := "no"
		if has {
			answer = "yes"
		}
		lines = append(lines, providerNames[p]+": "+answer)
	}
	return lines
}
