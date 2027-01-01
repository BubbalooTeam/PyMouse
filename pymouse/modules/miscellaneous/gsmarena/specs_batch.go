package gsmarena

import (
	"fmt"
	"strings"
	"time"

	"pymouse/pymouse/database/repositories"

	"github.com/sirupsen/logrus"
)

const specsBatchSize = 8

func UpdateDeviceSpecsBatch() error {
	now := time.Now()

	progress := repositories.GetDeviceSpecsProgress()

	if !progress.RetryAt.IsZero() && now.Before(progress.RetryAt) {
		return nil
	}

	devices, _, found := repositories.GetAllDevices()
	if !found || len(devices) == 0 {
		if !progress.NextRunAt.IsZero() && now.Before(progress.NextRunAt) {
			return nil
		}
		logrus.Info("GSMArena specs batch: no devices in catalog yet")
		progress.NextRunAt = now.Add(time.Hour)
		if err := repositories.SaveDeviceSpecsProgress(progress); err != nil {
			logrus.Errorf("Failed to save GSMArena specs progress: %v", err)
		}
		return nil
	}

	allSpecs, err := repositories.GetAllDeviceSpecs()
	if err != nil {
		return fmt.Errorf("failed to read device specs: %w", err)
	}

	var groupB, groupA []string
	for _, d := range devices {
		if d.ID == "" {
			continue
		}
		specs, exists := allSpecs[d.ID]
		if !exists {
			groupB = append(groupB, d.ID)
			continue
		}
		if deviceSpecsNeedRefresh(specs, now) {
			groupA = append(groupA, d.ID)
		}
	}

	targetGroup := "B"
	targetList := groupB
	if len(groupB) == 0 {
		targetGroup = "A"
		targetList = groupA
	}

	if len(targetList) == 0 {
		if !progress.NextRunAt.IsZero() && now.Before(progress.NextRunAt) {
			return nil
		}
		progress.ActiveGroup = ""
		progress.LastProcessedID = ""
		progress.ProcessedInBatch = 0
		progress.NextRunAt = now.Add(time.Hour)
		progress.RetryAt = time.Time{}
		progress.RetryPending = false
		if err := repositories.SaveDeviceSpecsProgress(progress); err != nil {
			logrus.Errorf("Failed to save GSMArena specs progress: %v", err)
		}
		return nil
	}

	progress.NextRunAt = time.Time{}

	startIdx := 0
	if progress.LastProcessedID != "" && progress.ActiveGroup == targetGroup {
		for i, id := range targetList {
			if id == progress.LastProcessedID {
				startIdx = i + 1
				break
			}
		}
	}

	endIdx := startIdx + specsBatchSize
	if endIdx > len(targetList) {
		endIdx = len(targetList)
	}

	processed := 0
	for i := startIdx; i < endIdx; i++ {
		deviceID := targetList[i]
		if _, err := fetchDevice(deviceID); err != nil {
			if strings.Contains(err.Error(), "[TooManyRequests]") || strings.Contains(err.Error(), "(429)") {
				progress.RetryAt = now.Add(6 * time.Hour)
				progress.RetryPending = true
				progress.ActiveGroup = targetGroup
				progress.LastProcessedID = deviceID
				progress.ProcessedInBatch = processed
				if saveErr := repositories.SaveDeviceSpecsProgress(progress); saveErr != nil {
					logrus.Errorf("Failed to save GSMArena specs progress after 429: %v", saveErr)
				}
				return fmt.Errorf("GSMArena specs batch rate limited: %w", err)
			}
			logrus.Errorf("GSMArena specs batch: failed to fetch specs for %s: %v", deviceID, err)
			continue
		}
		progress.LastProcessedID = deviceID
		processed++
	}
	progress.ProcessedInBatch = processed

	if endIdx >= len(targetList) {
		if targetGroup == "B" && len(groupA) > 0 {
			progress.ActiveGroup = "A"
			progress.LastProcessedID = ""
			progress.ProcessedInBatch = 0
		} else if targetGroup == "A" && len(groupB) > 0 {
			progress.ActiveGroup = "B"
			progress.LastProcessedID = ""
			progress.ProcessedInBatch = 0
		} else {
			progress.ActiveGroup = targetGroup
		}
	} else {
		progress.ActiveGroup = targetGroup
	}

	progress.RetryAt = time.Time{}
	progress.RetryPending = false

	if err := repositories.SaveDeviceSpecsProgress(progress); err != nil {
		logrus.Errorf("Failed to save GSMArena specs progress: %v", err)
	}

	logrus.Infof("GSMArena specs batch: processed %d specs (%s group, %d remaining)",
		processed, targetGroup, len(targetList)-endIdx)
	return nil
}
