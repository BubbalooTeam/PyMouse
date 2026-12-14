package models

import "time"

type DeviceSearchResult struct {
	ID          string `bson:"id" json:"id"`
	Name        string `bson:"name" json:"name"`
	Image       string `bson:"image" json:"image"`
	Description string `bson:"description" json:"description"`
}

type DeviceSpecification struct {
	Attrs string `bson:"name" json:"name"`
	Value string `bson:"value" json:"value"`
}

type DevicePhoneDetail struct {
	Category       string                `bson:"category" json:"category"`
	Specifications []DeviceSpecification `bson:"specifications" json:"specifications"`
}

type DeviceSpecs struct {
	Name         string              `bson:"name" json:"name"`
	URL          string              `bson:"url" json:"url"`
	ImageURL     string              `bson:"image_url" json:"image_url"`
	PhoneDetails []DevicePhoneDetail `bson:"phone_details" json:"phone_details"`
}

type DeviceDatabase struct {
	ID          string                 `bson:"_id"`
	AllDevices  []DeviceSearchResult   `bson:"all_devices" json:"all_devices"`
	Specs       map[string]DeviceSpecs `bson:"specs" json:"specs"`
	LastUpdated time.Time              `bson:"last_updated,omitempty" json:"last_updated,omitempty"`
}
