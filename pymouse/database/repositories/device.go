package repositories

import (
	"context"
	"regexp"
	"sync"
	"time"

	"pymouse/pymouse/database"
	"pymouse/pymouse/database/models"

	"github.com/sirupsen/logrus"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

const (
	deviceCatalogID          = "gsmarena"
	deviceSpecsProgressID    = "gsmarena_specs_progress"
	deviceBatchRelayID       = "gsmarena_batch_relay"
)

var (
	deviceCatalogMergeMu sync.Mutex
	deviceSpecsMergeMu   sync.Mutex
	deviceNumericID      = regexp.MustCompile(`-(\d+)$`)
)

// deviceIdentity uses GSMArena's numeric ID when present. The slug can vary
// between autocomplete and catalog listings for the same phone.
func deviceIdentity(deviceID string) string {
	if match := deviceNumericID.FindStringSubmatch(deviceID); len(match) == 2 {
		return "gsmarena:" + match[1]
	}
	return deviceID
}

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
	collection := database.NewMongoCollection("device_specs")
	var specs models.DeviceSpecs
	err := collection.FindOne(bson.M{"_id": deviceID}).Decode(&specs)
	if err == nil {
		return &specs, true
	}
	if err != mongo.ErrNoDocuments {
		logrus.Errorf("Failed to read cached device specifications for %s: %v", deviceID, err)
		return nil, false
	}

	// Read and migrate entries written by older versions in the catalog document.
	var catalog models.DeviceDatabase
	err = database.NewMongoCollection("device").FindOne(bson.M{"_id": deviceCatalogID}).Decode(&catalog)
	if err != nil {
		if err != mongo.ErrNoDocuments {
			logrus.Errorf("Failed to read cached device specifications for %s: %v", deviceID, err)
		}
		return nil, false
	}
	legacySpecs, found := catalog.Specs[deviceID]
	if !found {
		return nil, false
	}
	if err := SaveDeviceSpecs(deviceID, &legacySpecs); err != nil {
		logrus.Errorf("Failed to migrate cached device specifications for %s: %v", deviceID, err)
		return &legacySpecs, true
	}
	_, _ = database.NewMongoCollection("device").Collection.UpdateOne(
		context.Background(), bson.M{"_id": deviceCatalogID}, bson.M{"$unset": bson.M{"specs." + deviceID: ""}})
	return &legacySpecs, true
}

func SaveDeviceSpecs(deviceID string, specs *models.DeviceSpecs) error {
	data := bson.M{"name": specs.Name, "url": specs.URL, "image_url": specs.ImageURL, "phone_details": specs.PhoneDetails,
		"updated_at": specs.UpdatedAt, "retry_at": specs.RetryAt}
	return database.NewMongoCollection("device_specs").UpdateOne(bson.M{"_id": deviceID}, data)
}

func UpdateDeviceSpecsRefreshFailure(deviceID string, updatedAt, retryAt time.Time) error {
	return database.NewMongoCollection("device_specs").UpdateOne(bson.M{"_id": deviceID}, bson.M{
		"updated_at": updatedAt,
		"retry_at":   retryAt,
	})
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
			"next_refresh_at":        progress.NextRefreshAt,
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
		if device.ID == "" {
			changed = true
			continue
		}
		identity := deviceIdentity(device.ID)
		if index, exists := indexes[identity]; exists {
			// Keep the later catalog record. Scraped listing records follow the
			// initial autocomplete snapshot and carry canonical IDs and images.
			if merged[index] != device {
				changed = true
			}
			merged[index] = device
			changed = true
			continue
		}
		indexes[identity] = len(merged)
		merged = append(merged, device)
	}
	for _, device := range devices {
		if device.ID == "" {
			continue
		}
		identity := deviceIdentity(device.ID)
		if index, exists := indexes[identity]; exists {
			if merged[index] != device {
				changed = true
			}
			merged[index] = device
		} else {
			changed = true
			hasNew = true
			newDevices++
			indexes[identity] = len(merged)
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

// GetDevicesWithoutSpecs returns catalog device IDs that do not yet have a
// specs document in the device_specs collection.
func GetDevicesWithoutSpecs() ([]string, error) {
	devices, _, found := GetAllDevices()
	if !found || len(devices) == 0 {
		return nil, nil
	}

	collection := database.NewMongoCollection("device_specs")
	cursor, err := collection.FindAll(bson.M{})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(context.Background())

	hasSpecs := make(map[string]bool)
	for cursor.Next(context.Background()) {
		var doc struct {
			ID string `bson:"_id"`
		}
		if err := cursor.Decode(&doc); err != nil {
			continue
		}
		hasSpecs[doc.ID] = true
	}

	var missing []string
	for _, d := range devices {
		if d.ID != "" && !hasSpecs[d.ID] {
			missing = append(missing, d.ID)
		}
	}
	return missing, nil
}

// GetAllDeviceSpecs returns all cached specs keyed by device ID.
func GetAllDeviceSpecs() (map[string]*models.DeviceSpecs, error) {
	collection := database.NewMongoCollection("device_specs")
	cursor, err := collection.FindAll(bson.M{})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(context.Background())

	specs := make(map[string]*models.DeviceSpecs)
	for cursor.Next(context.Background()) {
		var doc models.DeviceSpecs
		if err := cursor.Decode(&doc); err != nil {
			continue
		}
		if doc.ID != "" {
			specs[doc.ID] = &doc
		}
	}
	return specs, nil
}

// GetDeviceBatchRelay returns the saved batch relay state.
func GetDeviceBatchRelay() models.DeviceBatchRelay {
	var relay models.DeviceBatchRelay
	err := database.NewMongoCollection("device").FindOne(bson.M{"_id": deviceBatchRelayID}).Decode(&relay)
	if err != nil && err != mongo.ErrNoDocuments {
		logrus.Errorf("Failed to read GSMArena batch relay: %v", err)
	}
	if relay.NextToRun == "" {
		relay.NextToRun = "catalog"
	}
	return relay
}

// SaveDeviceBatchRelay persists the batch relay state.
func SaveDeviceBatchRelay(relay models.DeviceBatchRelay) error {
	return database.NewMongoCollection("device").UpdateOne(
		bson.M{"_id": deviceBatchRelayID},
		bson.M{
			"next_to_run": relay.NextToRun,
		},
	)
}

// GetDeviceSpecsProgress returns the saved specs batch progress.
func GetDeviceSpecsProgress() models.DeviceSpecsProgress {
	var progress models.DeviceSpecsProgress
	err := database.NewMongoCollection("device").FindOne(bson.M{"_id": deviceSpecsProgressID}).Decode(&progress)
	if err != nil && err != mongo.ErrNoDocuments {
		logrus.Errorf("Failed to read GSMArena specs progress: %v", err)
	}
	return progress
}

// SaveDeviceSpecsProgress persists the specs batch progress.
func SaveDeviceSpecsProgress(progress models.DeviceSpecsProgress) error {
	return database.NewMongoCollection("device").UpdateOne(
		bson.M{"_id": deviceSpecsProgressID},
		bson.M{
			"last_processed_id":  progress.LastProcessedID,
			"active_group":       progress.ActiveGroup,
			"processed_in_batch": progress.ProcessedInBatch,
			"next_run_at":        progress.NextRunAt,
			"retry_at":           progress.RetryAt,
			"retry_pending":      progress.RetryPending,
		},
	)
}
