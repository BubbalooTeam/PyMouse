package weather

import (
	"errors"
	"strings"
)

// ErrLocationNotProvided is returned when /weather is used without a location
// and there is no saved location to fall back to (or the "save location"
// option is turned off). The command handler must keep showing its existing
// message for it ("A localização não foi fornecida para mim.").
var ErrLocationNotProvided = errors.New("weather: location not provided")

// LocationStore is implemented by the bot's persistence layer. Only these two
// operations are needed; the key is whatever identifies the "owner" of the
// saved location (user id, or chat id if it is per group).
type LocationStore interface {
	// GetSavedLocation returns "" when nothing has been saved.
	GetSavedLocation(ownerID string) (string, error)
	SetSavedLocation(ownerID, location string) error
}

// LocationSource says where the location used by the command came from.
type LocationSource int

const (
	LocationFromArgument LocationSource = iota // "/weather <place>"
	LocationFromSaved                          // "/weather"
)

// ResolvedLocation is the result of ResolveLocation.
type ResolvedLocation struct {
	Query  string
	Source LocationSource
	// ShouldSave is true when Query must be persisted after the weather was
	// fetched successfully (new place, or a different place than the saved one).
	ShouldSave bool
}

func sameLocation(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// ResolveLocation implements the /weather location rules:
//
//   - "/weather <place>": uses <place>. With the option enabled it is saved,
//     replacing the saved one when it is a different city.
//   - "/weather": uses the saved location. With the option disabled, or
//     nothing saved, returns ErrLocationNotProvided (the original error).
//
// saveEnabled is the user's "save location" setting.
func ResolveLocation(store LocationStore, ownerID, arg string, saveEnabled bool) (ResolvedLocation, error) {
	arg = strings.Join(strings.Fields(arg), " ")

	if arg != "" {
		res := ResolvedLocation{Query: arg, Source: LocationFromArgument}
		if !saveEnabled || store == nil {
			return res, nil
		}
		saved, err := store.GetSavedLocation(ownerID)
		if err != nil {
			// Reading failed: still show the weather, and try to save.
			res.ShouldSave = true
			return res, nil
		}
		res.ShouldSave = !sameLocation(saved, arg)
		return res, nil
	}

	if !saveEnabled || store == nil {
		return ResolvedLocation{}, ErrLocationNotProvided
	}
	saved, err := store.GetSavedLocation(ownerID)
	if err != nil || strings.TrimSpace(saved) == "" {
		return ResolvedLocation{}, ErrLocationNotProvided
	}
	return ResolvedLocation{Query: saved, Source: LocationFromSaved}, nil
}

// Persist saves the location when ResolveLocation asked for it. Call it only
// after the weather lookup succeeded, so a typo never overwrites a good
// saved location.
func (r ResolvedLocation) Persist(store LocationStore, ownerID string) error {
	if !r.ShouldSave || store == nil {
		return nil
	}
	return store.SetSavedLocation(ownerID, r.Query)
}

// ShowSaveLocationButton says whether the "Salvar Local" button must be added
// to the message: only when the user has the save-location option active.
func ShowSaveLocationButton(saveEnabled bool) bool {
	return saveEnabled
}

// SaveLocationFromToken handles a tap on the "Salvar Local" button: it saves
// the location of the cached card. It returns false when the token expired.
func SaveLocationFromToken(store LocationStore, ownerID, token string) (saved string, ok bool, err error) {
	resp, _, found := GetCachedWeather(token)
	if !found || resp == nil || strings.TrimSpace(resp.Query) == "" || store == nil {
		return "", false, nil
	}
	if err := store.SetSavedLocation(ownerID, resp.Query); err != nil {
		return "", true, err
	}
	return resp.Query, true, nil
}
