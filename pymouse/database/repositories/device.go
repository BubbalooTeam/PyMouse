package repositories

import (
	"sync"
	"time"

	"pymouse/pymouse/database"
	"pymouse/pymouse/database/models"

	"github.com/sirupsen/logrus"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

const deviceCatalogID = "gsmarena"

var deviceCatalogMergeMu sync.Mutex

func GetAllDevices() ([]models.DeviceSearchResult, time.Time, bool) {
	var catalog models.DeviceDatabase
	err := database.NewMongoCollection("device").FindOne(bson.M{"_id": deviceCatalogID}).Decode(&catalog)
	if err == mongo.ErrNoDocuments {
		return nil, time.Time{}, false
	}
	if err != nil {
		logrus.Errorf("Failed to read GSMArena device catalog: %v", err)
		return nil, time.Time{}, false
	}
	return catalog.AllDevices, catalog.LastUpdated, true
}

func GetDeviceSpecs(deviceID string) (*models.DeviceSpecs, bool) {
	var catalog models.DeviceDatabase
	err := database.NewMongoCollection("device").FindOne(bson.M{"_id": deviceCatalogID}).Decode(&catalog)
	if err != nil {
		if err != mongo.ErrNoDocuments {
			logrus.Errorf("Failed to read cached device specifications for %s: %v", deviceID, err)
		}
		return nil, false
	}
	specs, found := catalog.Specs[deviceID]
	if !found {
		return nil, false
	}
	return &specs, true
}

func SaveDeviceSpecs(deviceID string, specs *models.DeviceSpecs) error {
	return database.NewMongoCollection("device").UpdateOne(
		bson.M{"_id": deviceCatalogID},
		bson.M{"specs." + deviceID: specs},
	)
}

func UpdateDeviceSpecsRefreshFailure(deviceID string, updatedAt, retryAt time.Time) error {
	return database.NewMongoCollection("device").UpdateOne(
		bson.M{"_id": deviceCatalogID},
		bson.M{
			"specs." + deviceID + ".updated_at": updatedAt,
			"specs." + deviceID + ".retry_at":   retryAt,
		},
	)
}

func UpdateDeviceCatalogLastUpdated(updatedAt time.Time) error {
	return database.NewMongoCollection("device").UpdateOne(
		bson.M{"_id": deviceCatalogID},
		bson.M{"last_updated": updatedAt},
	)
}

func GetDeviceCatalogProgress() models.DeviceCatalogProgress {
	var progress models.DeviceCatalogProgress
	err := database.NewMongoCollection("device").FindOne(bson.M{"_id": deviceCatalogID + "_progress"}).Decode(&progress)
	if err != nil {
		if err != mongo.ErrNoDocuments {
			logrus.Errorf("Failed to read GSMArena device catalog progress: %v", err)
		}
		progress = models.DeviceCatalogProgress{Page: 1, MaxPages: make(map[string]int), Mode: "discover"}
	}
	if progress.MaxPages == nil {
		progress.MaxPages = make(map[string]int)
	}
	if progress.RefreshPageByBrand == nil {
		progress.RefreshPageByBrand = make(map[string]int)
	}
	if progress.Mode == "" {
		progress.Mode = "discover"
	}
	return progress
}

func SaveDeviceCatalogProgress(progress models.DeviceCatalogProgress) error {
	return database.NewMongoCollection("device").UpdateOne(
		bson.M{"_id": deviceCatalogID + "_progress"},
		bson.M{
			"brand_index":            progress.BrandIndex,
			"page":                   progress.Page,
			"max_pages":              progress.MaxPages,
			"mode":                   progress.Mode,
			"refresh_active":         progress.RefreshActive,
			"refresh_brands":         progress.RefreshBrands,
			"previous_refresh_order": progress.PreviousRefreshOrder,
			"refresh_page_by_brand":  progress.RefreshPageByBrand,
			"refresh_done_brands":    progress.RefreshDoneBrands,
			"retry_at":               progress.RetryAt,
			"retry_pending":          progress.RetryPending,
			"retry_attempt":          progress.RetryAttempt,
			"next_batch_at":          progress.NextBatchAt,
			"pending_pages":          progress.PendingPages,
			"completed_pages":        progress.CompletedPages,
			"cycle_new_devices":      progress.CycleNewDevices,
		},
	)
}

func MergeAllDevices(devices []models.DeviceSearchResult, updatedAt time.Time) error {
	_, err := MergeAllDevicesIfChanged(devices, updatedAt)
	return err
}

func MergeAllDevicesIfChanged(devices []models.DeviceSearchResult, updatedAt time.Time) (bool, error) {
	_, _, changed, err := mergeAllDevices(devices, updatedAt)
	return changed, err
}

func MergeAllDevicesAndReportNew(devices []models.DeviceSearchResult, updatedAt time.Time) (bool, error) {
	hasNew, _, _, err := mergeAllDevices(devices, updatedAt)
	return hasNew, err
}

func MergeAllDevicesWithCheckpoint(
	devices []models.DeviceSearchResult,
	updatedAt time.Time,
	checkpoint func(hasNew bool, newDevices int) error,
) (bool, int, error) {
	hasNew, newDevices, _, err := mergeAllDevicesWithCheckpoint(devices, updatedAt, checkpoint)
	return hasNew, newDevices, err
}

func mergeAllDevices(devices []models.DeviceSearchResult, updatedAt time.Time) (bool, int, bool, error) {
	return mergeAllDevicesWithCheckpoint(devices, updatedAt, nil)
}

func mergeAllDevicesWithCheckpoint(
	devices []models.DeviceSearchResult,
	updatedAt time.Time,
	checkpoint func(hasNew bool, newDevices int) error,
) (bool, int, bool, error) {
	deviceCatalogMergeMu.Lock()
	defer deviceCatalogMergeMu.Unlock()

	collection := database.NewMongoCollection("device")
	var catalog models.DeviceDatabase
	err := collection.FindOne(bson.M{"_id": deviceCatalogID}).Decode(&catalog)
	if err != nil && err != mongo.ErrNoDocuments {
		return false, 0, false, err
	}

	merged := make([]models.DeviceSearchResult, 0, len(catalog.AllDevices)+len(devices))
	indexes := make(map[string]int, len(catalog.AllDevices)+len(devices))
	changed := false
	hasNew := false
	newDevices := 0
	for _, device := range catalog.AllDevices {
		if _, exists := indexes[device.ID]; exists {
			continue
		}
		indexes[device.ID] = len(merged)
		merged = append(merged, device)
	}
	for _, device := range devices {
		if device.ID == "" {
			continue
		}
		if index, exists := indexes[device.ID]; exists {
			if merged[index] != device {
				changed = true
			}
			merged[index] = device
		} else {
			changed = true
			hasNew = true
			newDevices++
			indexes[device.ID] = len(merged)
			merged = append(merged, device)
		}
	}
	if checkpoint != nil {
		if err := checkpoint(hasNew, newDevices); err != nil {
			return false, 0, false, err
		}
	}
	if err := collection.UpdateOne(bson.M{"_id": deviceCatalogID}, bson.M{
		"all_devices":  merged,
		"last_updated": updatedAt,
	}); err != nil {
		return false, 0, false, err
	}
	return hasNew, newDevices, changed, nil
}
