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
	catalogRefreshMu  sync.Mutex
	batchLifecycleMu  sync.Mutex
	batchUpdatesWG    sync.WaitGroup
	batchStopping     bool
)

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
	retryDue := !progress.RetryAt.IsZero() && !now.Before(progress.RetryAt)
	if !progress.RetryAt.IsZero() && !retryDue {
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
				progress.RetryAt = time.Now().Add(6 * time.Hour)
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

func nextCatalogBatchCheck(now time.Time) time.Time {
	return now.Truncate(30 * time.Minute).Add(30 * time.Minute)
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
		gocron.CronJob("0,30 * * * *", false),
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

	batchLifecycleMu.Lock()
	batchStopping = true
	batchLifecycleMu.Unlock()
	batchUpdatesWG.Wait()
}
