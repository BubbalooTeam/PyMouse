package repositories

import (
	"time"

	"pymouse/pymouse/database"
	"pymouse/pymouse/database/models"

	"github.com/sirupsen/logrus"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

const deviceCatalogID = "gsmarena"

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

func UpdateDeviceCatalogLastUpdated(updatedAt time.Time) error {
	return database.NewMongoCollection("device").UpdateOne(
		bson.M{"_id": deviceCatalogID},
		bson.M{"last_updated": updatedAt},
	)
}

func MergeAllDevices(devices []models.DeviceSearchResult, updatedAt time.Time) error {
	collection := database.NewMongoCollection("device")
	var catalog models.DeviceDatabase
	err := collection.FindOne(bson.M{"_id": deviceCatalogID}).Decode(&catalog)
	if err != nil && err != mongo.ErrNoDocuments {
		return err
	}

	merged := make([]models.DeviceSearchResult, 0, len(catalog.AllDevices)+len(devices))
	indexes := make(map[string]int, len(catalog.AllDevices)+len(devices))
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
			merged[index] = device
		} else {
			indexes[device.ID] = len(merged)
			merged = append(merged, device)
		}
	}
	return collection.UpdateOne(bson.M{"_id": deviceCatalogID}, bson.M{
		"all_devices":  merged,
		"last_updated": updatedAt,
	})
}
