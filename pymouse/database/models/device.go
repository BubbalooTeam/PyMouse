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
	ID           string              `bson:"_id,omitempty" json:"-"`
	Name         string              `bson:"name" json:"name"`
	URL          string              `bson:"url" json:"url"`
	ImageURL     string              `bson:"image_url" json:"image_url"`
	PhoneDetails []DevicePhoneDetail `bson:"phone_details" json:"phone_details"`
	UpdatedAt    time.Time           `bson:"updated_at,omitempty" json:"updated_at,omitempty"`
	RetryAt      time.Time           `bson:"retry_at,omitempty" json:"-"`
}

type DeviceDatabase struct {
	ID          string                 `bson:"_id"`
	AllDevices  []DeviceSearchResult   `bson:"all_devices" json:"all_devices"`
	Specs       map[string]DeviceSpecs `bson:"specs" json:"specs"`
	LastUpdated time.Time              `bson:"last_updated,omitempty" json:"last_updated,omitempty"`
}

type DeviceCatalogProgress struct {
	BrandIndex           int                    `bson:"brand_index"`
	Page                 int                    `bson:"page"`
	MaxPages             map[string]int         `bson:"max_pages"`
	Mode                 string                 `bson:"mode"`
	RefreshActive        bool                   `bson:"refresh_active"`
	RefreshBrands        []string               `bson:"refresh_brands"`
	PreviousRefreshOrder []string               `bson:"previous_refresh_order"`
	RefreshPageByBrand   map[string]int         `bson:"refresh_page_by_brand"`
	RefreshDoneBrands    []string               `bson:"refresh_done_brands"`
	RetryAt              time.Time              `bson:"retry_at,omitempty"`
	RetryPending         bool                   `bson:"retry_pending"`
	RetryAttempt         bool                   `bson:"retry_attempt"`
	NextBatchAt          time.Time              `bson:"next_batch_at,omitempty"`
	PendingPages         []PendingCatalogPage   `bson:"pending_pages"`
	CompletedPages       []CompletedCatalogPage `bson:"completed_pages"`
	CycleNewDevices      int                    `bson:"cycle_new_devices"`
	NextRefreshAt        time.Time              `bson:"next_refresh_at,omitempty"`
}

type PendingCatalogPage struct {
	BrandSlug  string               `bson:"brand_slug"`
	Page       int                  `bson:"page"`
	HasNew     bool                 `bson:"has_new"`
	NewDevices int                  `bson:"new_devices"`
	MaxPages   int                  `bson:"max_pages,omitempty"`
	Devices    []DeviceSearchResult `bson:"devices"`
}

type CompletedCatalogPage struct {
	BrandSlug string `bson:"brand_slug"`
	Page      int    `bson:"page"`
}

// DeviceBatchRelay tracks which batch (catalog or specs) should run next in
// the alternating scheduler relay.
type DeviceBatchRelay struct {
	NextToRun string `bson:"next_to_run"` // "catalog" or "specs"
}

// DeviceSpecsProgress tracks the state of the background specs batch processor.
type DeviceSpecsProgress struct {
	LastProcessedID  string    `bson:"last_processed_id"`
	ActiveGroup      string    `bson:"active_group"` // "B" = missing specs, "A" = needs refresh
	ProcessedInBatch int       `bson:"processed_in_batch"`
	NextRunAt        time.Time `bson:"next_run_at,omitempty"`
	RetryAt          time.Time `bson:"retry_at,omitempty"`
	RetryPending     bool      `bson:"retry_pending"`
}
