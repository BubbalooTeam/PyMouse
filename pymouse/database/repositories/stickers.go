package repositories

import (
	"pymouse/pymouse/database"
	"pymouse/pymouse/database/models"

	"go.mongodb.org/mongo-driver/bson"
)

// GetStickerPacks returns the sticker packs tracked for userID, in the order
// they were added (nil when the user has none).
func GetStickerPacks(userID int64) []models.StickerPack {
	ui := FindUser(userID, "")
	if ui == nil {
		return nil
	}
	return ui.Stickers.Packs
}

// GetDefaultStickerPack returns the user's default pack, falling back to the
// first tracked one when none is explicitly marked, or nil when they have no
// tracked packs at all.
func GetDefaultStickerPack(userID int64) *models.StickerPack {
	packs := GetStickerPacks(userID)
	for i := range packs {
		if packs[i].IsDefault {
			return &packs[i]
		}
	}
	if len(packs) > 0 {
		return &packs[0]
	}
	return nil
}

// UpsertStickerPack records a pack. A brand new pack becomes the default when
// no other pack is currently marked as default.
func UpsertStickerPack(userID int64, packID, title, packType string) {
	packs := GetStickerPacks(userID)
	isDefault := true
	for i := range packs {
		if packs[i].PackID == packID {
			packs[i].Title = title
			packs[i].PackType = packType
			saveStickerPacks(userID, packs)
			return
		}
		if packs[i].IsDefault {
			isDefault = false
		}
	}
	packs = append(packs, models.StickerPack{
		PackID: packID, Title: title, PackType: packType,
		PackIndex: len(packs) + 1, IsDefault: isDefault,
	})
	saveStickerPacks(userID, packs)
}

// RemoveStickerPack drops a pack from the user's tracked list (the pack was
// deleted, or Telegram no longer recognizes it). If it was the default, the
// first remaining pack (if any) becomes the new default.
func RemoveStickerPack(userID int64, packID string) {
	packs := GetStickerPacks(userID)
	out := make([]models.StickerPack, 0, len(packs))
	wasDefault := false
	for _, p := range packs {
		if p.PackID == packID {
			wasDefault = p.IsDefault
			continue
		}
		out = append(out, p)
	}
	if wasDefault && len(out) > 0 {
		out[0].IsDefault = true
	}
	for i := range out {
		out[i].PackIndex = i + 1
	}
	saveStickerPacks(userID, out)
}

// SetDefaultStickerPack marks packID as the user's default pack, clearing the
// flag on every other tracked pack.
func SetDefaultStickerPack(userID int64, packID string) {
	packs := GetStickerPacks(userID)
	for i := range packs {
		packs[i].IsDefault = packs[i].PackID == packID
	}
	saveStickerPacks(userID, packs)
}

func saveStickerPacks(userID int64, packs []models.StickerPack) {
	users := database.NewMongoCollection("users")
	users.UpdateOne(bson.M{"user_id": userID}, bson.M{"stickers.packs": packs})
}
