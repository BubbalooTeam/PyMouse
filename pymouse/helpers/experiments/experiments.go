// Package experiments is the registry of per-user experiments toggled with
// /experiment <key> <value>.
//
// Every experiment has an integer value. 0 always means disabled / not
// applicable. Boolean experiments only accept 0 and 1; variant experiments
// accept 0..len(Variants), where value N selects Variants[N-1].
package experiments

import (
	"sort"

	"pymouse/pymouse/database/repositories"
)

type Kind string

const (
	KindBoolean Kind = "boolean"
	KindVariant Kind = "variant"
)

type Experiment struct {
	Key         string
	Description string
	Kind        Kind
	// Variants names the values 1..N of a variant experiment.
	Variants []string
	// Default is the value used when the user has not set one.
	// 0 = disabled.
	Default int
}

const (
	ListenBrainzForceCoverProvider = "2027-01-listeningbrainz-force-specific-cover-provider"
	CoverProviderVisible           = "2026-12-lc-provider-visible"
	ListenBrainzSoundMatch         = "2026-12-listeningbrainz-sound-match"
)

// Registry holds every available experiment. Change Default here to turn an
// experiment on for everyone who has not set their own value.
var Registry = map[string]Experiment{
	ListenBrainzSoundMatch: {
		Key:         ListenBrainzSoundMatch,
		Description: "When no ListenBrainz (/lb) cover is found, searches again with the title stripped of version tags like \"(G Life)\" and one artist at a time, checking that enough artists match. Runs before falling back to the YouTube thumbnail or the placeholder.",
		Kind:        KindBoolean,
		Default:     1,
	},
	CoverProviderVisible: {
		Key:         CoverProviderVisible,
		Description: "Draws a HyperCam-style watermark naming the cover art provider on the now-playing cards (/lt, /lb, /sf).",
		Kind:        KindBoolean,
		Default:     0,
	},
	ListenBrainzForceCoverProvider: {
		Key:         ListenBrainzForceCoverProvider,
		Description: "Forces the ListenBrainz (/lb) cover art to come from a single provider. When the provider has no matching cover, the placeholder is shown.",
		Kind:        KindVariant,
		Variants:    []string{"Cover Art Archive", "Deezer", "iTunes", "YouTube"},
		Default:     0,
	},
}

// Get returns a registered experiment.
func Get(key string) (Experiment, bool) {
	exp, ok := Registry[key]
	return exp, ok
}

// List returns the registered experiments sorted by key.
func List() []Experiment {
	out := make([]Experiment, 0, len(Registry))
	for _, exp := range Registry {
		out = append(out, exp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// MaxValue is the highest value the experiment accepts.
func (e Experiment) MaxValue() int {
	if e.Kind == KindBoolean {
		return 1
	}
	return len(e.Variants)
}

// ValueName describes a value: "disabled", "enabled" or the variant name.
func (e Experiment) ValueName(value int) string {
	switch {
	case value <= 0:
		return "disabled"
	case e.Kind == KindBoolean:
		return "enabled"
	case value <= len(e.Variants):
		return e.Variants[value-1]
	}
	return "unknown"
}

// Value returns the user's value for an experiment, falling back to its
// default. Unknown experiments and out-of-range values are 0 (disabled).
func Value(userID int64, key string) int {
	exp, ok := Registry[key]
	if !ok {
		return 0
	}
	value := exp.Default
	if userID != 0 {
		if v, set := repositories.GetUserExperiment(userID, key); set {
			value = v
		}
	}
	if value < 0 || value > exp.MaxValue() {
		return 0
	}
	return value
}

// Enabled reports whether a boolean experiment is on for the user.
func Enabled(userID int64, key string) bool {
	return Value(userID, key) == 1
}
