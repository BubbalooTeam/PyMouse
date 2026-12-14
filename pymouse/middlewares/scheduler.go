package middlewares

import (
	"sync"
	"time"

	"pymouse/pymouse/database/models"
	"pymouse/pymouse/database/repositories"

	"github.com/go-co-op/gocron/v2"
	"github.com/sirupsen/logrus"
)

const deviceCatalogRefreshInterval = 5 * 24 * time.Hour

var (
	deviceSchedulerMu sync.Mutex
	deviceScheduler   gocron.Scheduler
	catalogRefreshMu  sync.Mutex
)

func RefreshDeviceCatalogIfDue(fetchDevices func() ([]models.DeviceSearchResult, error)) {
	catalogRefreshMu.Lock()
	defer catalogRefreshMu.Unlock()

	_, lastUpdated, found := repositories.GetAllDevices()
	if found && time.Since(lastUpdated) < deviceCatalogRefreshInterval {
		return
	}

	devices, err := fetchDevices()
	if err != nil {
		logrus.Errorf("Failed to refresh GSMArena device catalog: %v", err)
		markDeviceCatalogAttempt()
		return
	}
	if len(devices) == 0 {
		logrus.Warn("GSMArena returned an empty device catalog; keeping the existing catalog")
		markDeviceCatalogAttempt()
		return
	}
	if err := repositories.MergeAllDevices(devices, time.Now()); err != nil {
		logrus.Errorf("Failed to save refreshed GSMArena device catalog: %v", err)
		markDeviceCatalogAttempt()
		return
	}
	logrus.Infof("GSMArena device catalog refreshed with %d devices", len(devices))
}

func markDeviceCatalogAttempt() {
	if err := repositories.UpdateDeviceCatalogLastUpdated(time.Now()); err != nil {
		logrus.Errorf("Failed to update GSMArena catalog last_updated: %v", err)
	}
}

func StartDeviceCatalogScheduler(refresh func()) error {
	location, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		location = time.Local
	}

	scheduler, err := gocron.NewScheduler(gocron.WithLocation(location))
	if err != nil {
		return err
	}
	if _, err := scheduler.NewJob(
		gocron.CronJob("5 0 * * *", false),
		gocron.NewTask(refresh),
	); err != nil {
		_ = scheduler.Shutdown()
		return err
	}

	deviceSchedulerMu.Lock()
	if deviceScheduler != nil {
		deviceSchedulerMu.Unlock()
		_ = scheduler.Shutdown()
		return nil
	}
	deviceScheduler = scheduler
	deviceSchedulerMu.Unlock()

	scheduler.Start()
	return nil
}

func StopDeviceCatalogScheduler() {
	deviceSchedulerMu.Lock()
	scheduler := deviceScheduler
	deviceScheduler = nil
	deviceSchedulerMu.Unlock()

	if scheduler != nil {
		if err := scheduler.Shutdown(); err != nil {
			logrus.Errorf("Failed to stop device catalog scheduler: %v", err)
		}
	}
}
