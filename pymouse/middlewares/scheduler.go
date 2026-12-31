package middlewares

import (
	"strings"
	"sync"
	"time"

	"pymouse/pymouse/database/repositories"

	"github.com/go-co-op/gocron/v2"
	"github.com/sirupsen/logrus"
)

const deviceCatalogRefreshInterval = 5 * 24 * time.Hour

var (
	deviceSchedulerMu sync.Mutex
	deviceScheduler   gocron.Scheduler
	deviceBatchMu     sync.Mutex
	batchLifecycleMu  sync.Mutex
	batchUpdatesWG    sync.WaitGroup
	batchStopping     bool

	gsmarenaUpdateCatalogBatch func() error
	gsmarenaUpdateSpecsBatch   func() error
)

// minRetryAt ignora datas de retry absurdas antigas (ex. zero time do Go
// persistido como 0001 no MongoDB) para não travar o scheduler.
var minRetryAt = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// normalizeRetryAt trata datas de retry inválidas/antigas como se não houvesse
// retry agendado, evitando que o catálogo fique travado por valores residuais
// no banco.
func normalizeRetryAt(t time.Time) time.Time {
	if t.IsZero() || t.Before(minRetryAt) {
		return time.Time{}
	}
	return t
}

func RefreshDeviceCatalogBatch(update func() error) {
	refreshDeviceCatalogBatch(update, false)
}

func ResumeDeviceCatalogBatch(update func() error) {
	refreshDeviceCatalogBatch(update, true)
}

func refreshDeviceCatalogBatch(update func() error, startup bool) {
	batchLifecycleMu.Lock()
	if batchStopping {
		batchLifecycleMu.Unlock()
		return
	}
	batchUpdatesWG.Add(1)
	batchLifecycleMu.Unlock()
	defer batchUpdatesWG.Done()

	deviceBatchMu.Lock()
	defer deviceBatchMu.Unlock()

	catalogRefreshMu.Lock()
	defer catalogRefreshMu.Unlock()
	batchLifecycleMu.Lock()
	stopping := batchStopping
	batchLifecycleMu.Unlock()
	if stopping {
		return
	}

	_, lastUpdated, found := repositories.GetAllDevices()
	progress := repositories.GetDeviceCatalogProgress()
	now := time.Now()
	retryAt := normalizeRetryAt(progress.RetryAt)
	retryDue := !retryAt.IsZero() && !now.Before(retryAt)
	if !retryAt.IsZero() && !retryDue {
		return
	}
	if retryDue {
		if progress.RetryPending {
			progress.RetryPending = false
			progress.RetryAttempt = true
		}
		progress.RetryAt = time.Time{}
		if err := repositories.SaveDeviceCatalogProgress(progress); err != nil {
			logrus.Errorf("Failed to prepare GSMArena catalog retry: %v", err)
			return
		}
	}
	incomplete := progress.Mode != "refresh" || progress.RefreshActive || len(progress.RefreshBrands) > 0 || len(progress.PendingPages) > 0
	if startup && !retryDue && incomplete && !progress.NextBatchAt.IsZero() && !now.Before(progress.NextBatchAt) {
		progress.NextBatchAt = nextCatalogBatchCheck(now)
		if err := repositories.SaveDeviceCatalogProgress(progress); err != nil {
			logrus.Errorf("Failed to defer GSMArena resume to the next half-hour check: %v", err)
		}
		return
	}
	if !retryDue {
		if !incomplete {
			if !progress.NextRefreshAt.IsZero() && now.Before(progress.NextRefreshAt) {
				return
			}
			if found && now.Sub(lastUpdated) < deviceCatalogRefreshInterval {
				return
			}
		} else if !progress.NextBatchAt.IsZero() && now.Before(progress.NextBatchAt) {
			return
		}
	}

	err := update()
	if err != nil {
		logrus.Errorf("Failed to update GSMArena device catalog batch: %v", err)
		progress = repositories.GetDeviceCatalogProgress()
		if progress.RetryAt.IsZero() || !time.Now().Before(progress.RetryAt) {
			switch {
			case progress.RetryAttempt:
				progress.RetryAttempt = false
				progress.RetryPending = false
				progress.RetryAt = time.Now().Add(deviceCatalogRefreshInterval)
				logrus.Warn("GSMArena retry failed; next attempt is scheduled in five days")
			case strings.Contains(err.Error(), "[TooManyRequests]") || strings.Contains(err.Error(), "(429)"):
				progress.RetryPending = true
				progress.RetryAt = now.Add(6 * time.Hour)
				logrus.Warn("GSMArena returned 429; one retry is scheduled in six hours")
			default:
				progress.NextBatchAt = nextCatalogBatchCheck(time.Now())
			}
		}
		if progress.RetryAt.IsZero() {
			progress.NextBatchAt = nextCatalogBatchCheck(time.Now())
		}
		if saveErr := repositories.SaveDeviceCatalogProgress(progress); saveErr != nil {
			logrus.Errorf("Failed to save GSMArena retry schedule: %v", saveErr)
		}
		markDeviceCatalogAttempt()
		return
	}
	progress = repositories.GetDeviceCatalogProgress()
	progress.RetryAt = time.Time{}
	progress.RetryPending = false
	progress.RetryAttempt = false
	progress.NextBatchAt = nextCatalogBatchCheck(time.Now())
	if err := repositories.SaveDeviceCatalogProgress(progress); err != nil {
		logrus.Errorf("Failed to clear GSMArena retry state: %v", err)
	}
	markDeviceCatalogAttempt()
	logrus.Info("GSMArena device catalog batch updated")
}

var catalogRefreshMu sync.Mutex

func nextCatalogBatchCheck(now time.Time) time.Time {
	return now.Truncate(30 * time.Minute).Add(30 * time.Minute)
}

func markDeviceCatalogAttempt() {
	if err := repositories.UpdateDeviceCatalogLastUpdated(time.Now()); err != nil {
		logrus.Errorf("Failed to update GSMArena catalog last_updated: %v", err)
	}
}

func SetBatchUpdateFuncs(catalog, specs func() error) {
	gsmarenaUpdateCatalogBatch = catalog
	gsmarenaUpdateSpecsBatch = specs
}

func deviceCatalogNeedsUpdate(now time.Time) bool {
	_, lastUpdated, found := repositories.GetAllDevices()
	progress := repositories.GetDeviceCatalogProgress()

	retryAt := normalizeRetryAt(progress.RetryAt)
	retryDue := !retryAt.IsZero() && !now.Before(retryAt)
	if !retryAt.IsZero() && !retryDue {
		return false
	}
	if retryDue {
		return true
	}

	incomplete := progress.Mode != "refresh" || progress.RefreshActive || len(progress.RefreshBrands) > 0 || len(progress.PendingPages) > 0
	if incomplete {
		if !progress.NextBatchAt.IsZero() && now.Before(progress.NextBatchAt) {
			return false
		}
		return true
	}

	if !progress.NextRefreshAt.IsZero() && now.Before(progress.NextRefreshAt) {
		return false
	}
	if found && now.Sub(lastUpdated) < deviceCatalogRefreshInterval {
		return false
	}
	return true
}

func DeviceBatchRelay() {
	deviceBatchMu.Lock()
	defer deviceBatchMu.Unlock()

	relay := repositories.GetDeviceBatchRelay()
	if relay.NextToRun == "" {
		relay.NextToRun = "catalog"
	}

	now := time.Now()

	if relay.NextToRun == "catalog" {
		relay.NextToRun = "specs"
		if err := repositories.SaveDeviceBatchRelay(relay); err != nil {
			logrus.Errorf("Failed to save GSMArena batch relay state (catalog->specs): %v", err)
		}
		if gsmarenaUpdateCatalogBatch != nil {
			RefreshDeviceCatalogBatch(gsmarenaUpdateCatalogBatch)
		}
	} else {
		if deviceCatalogNeedsUpdate(now) {
			relay.NextToRun = "specs"
			if err := repositories.SaveDeviceBatchRelay(relay); err != nil {
				logrus.Errorf("Failed to save GSMArena batch relay state (specs deferred for catalog): %v", err)
			}
			logrus.Warn("GSMArena specs batch deferred: catalog needs update")
			if gsmarenaUpdateCatalogBatch != nil {
				RefreshDeviceCatalogBatch(gsmarenaUpdateCatalogBatch)
			}
			return
		}
		relay.NextToRun = "catalog"
		if err := repositories.SaveDeviceBatchRelay(relay); err != nil {
			logrus.Errorf("Failed to save GSMArena batch relay state (specs->catalog): %v", err)
		}
		if gsmarenaUpdateSpecsBatch != nil {
			RefreshDeviceSpecsBatch(gsmarenaUpdateSpecsBatch)
		}
	}
}

func RefreshDeviceSpecsBatch(update func() error) {
	refreshDeviceSpecsBatch(update, false)
}

func ResumeDeviceSpecsBatch(update func() error) {
	refreshDeviceSpecsBatch(update, true)
}

func refreshDeviceSpecsBatch(update func() error, startup bool) {
	batchLifecycleMu.Lock()
	if batchStopping {
		batchLifecycleMu.Unlock()
		return
	}
	batchUpdatesWG.Add(1)
	batchLifecycleMu.Unlock()
	defer batchUpdatesWG.Done()

	deviceBatchMu.Lock()
	defer deviceBatchMu.Unlock()

	now := time.Now()
	progress := repositories.GetDeviceSpecsProgress()

	if !progress.RetryAt.IsZero() && now.Before(progress.RetryAt) {
		return
	}

	if err := update(); err != nil {
		logrus.Errorf("Failed to update GSMArena device specs batch: %v", err)
		progress = repositories.GetDeviceSpecsProgress()
		if strings.Contains(err.Error(), "[TooManyRequests]") || strings.Contains(err.Error(), "(429)") {
			progress.RetryPending = true
			progress.RetryAt = now.Add(6 * time.Hour)
			logrus.Warn("GSMArena specs batch returned 429; retry scheduled in six hours")
		}
		if saveErr := repositories.SaveDeviceSpecsProgress(progress); saveErr != nil {
			logrus.Errorf("Failed to save GSMArena specs retry schedule: %v", saveErr)
		}
		return
	}

	progress = repositories.GetDeviceSpecsProgress()
	progress.RetryAt = time.Time{}
	progress.RetryPending = false
	if saveErr := repositories.SaveDeviceSpecsProgress(progress); saveErr != nil {
		logrus.Errorf("Failed to clear GSMArena specs retry state: %v", saveErr)
	}
	logrus.Info("GSMArena device specs batch updated")
}

func StartDeviceScheduler(catalogRefresh, specsRefresh func()) error {
	SetBatchUpdateFuncs(
		func() error { catalogRefresh(); return nil },
		func() error { specsRefresh(); return nil },
	)

	location, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		location = time.Local
	}

	scheduler, err := gocron.NewScheduler(gocron.WithLocation(location))
	if err != nil {
		return err
	}
	if _, err := scheduler.NewJob(
		gocron.CronJob("0,30 * * * *", false),
		gocron.NewTask(DeviceBatchRelay),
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

func StopDeviceScheduler() {
	deviceSchedulerMu.Lock()
	scheduler := deviceScheduler
	deviceScheduler = nil
	deviceSchedulerMu.Unlock()

	if scheduler != nil {
		if err := scheduler.Shutdown(); err != nil {
			logrus.Errorf("Failed to stop GSMArena device scheduler: %v", err)
		}
	}

	batchLifecycleMu.Lock()
	batchStopping = true
	batchLifecycleMu.Unlock()
	batchUpdatesWG.Wait()
}

func StartDeviceCatalogScheduler(refresh func()) error {
	return StartDeviceScheduler(refresh, nil)
}

func StopDeviceCatalogScheduler() {
	StopDeviceScheduler()
}

func StartDeviceSpecsScheduler(refresh func()) error {
	return StartDeviceScheduler(nil, refresh)
}

func StopDeviceSpecsScheduler() {
	StopDeviceScheduler()
}
