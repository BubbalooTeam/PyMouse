package gsmarena

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"pymouse/pymouse/database/models"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/rapidhttp"

	"github.com/PuerkitoBio/goquery"
	"github.com/sirupsen/logrus"
)

const catalogPagesPerBatch = 8

var catalogBrandURL = regexp.MustCompile(`^([^/]+)-phones-(\d+)\.php$`)

type catalogBrand struct {
	name string
	slug string
	id   string
	url  string
}

type catalogPageTask struct {
	brand                catalogBrand
	brandIndex           int
	page                 int
	checkpointed         bool
	checkpointHasNew     bool
	checkpointNewDevices int
	checkpointMaxPages   int
	checkpointDevices    []models.DeviceSearchResult
}

type catalogPageResult struct {
	devices    []models.DeviceSearchResult
	maxPages   int
	hasNew     bool
	newDevices int
	err        error
}

var catalogUpdateMu sync.Mutex

// UpdateDeviceCatalogBatch fetches at most eight brand listing pages and merges
// each completed page immediately, so interruption never discards prior pages.
func UpdateDeviceCatalogBatch() error {
	catalogUpdateMu.Lock()
	defer catalogUpdateMu.Unlock()

	if err := initializeEmptyDeviceCatalog(); err != nil {
		return err
	}

	home, err := getDataFromURL("")
	if err != nil {
		return err
	}
	brands, err := parseCatalogBrands(home)
	if err != nil {
		return err
	}
	if len(brands) == 0 {
		return fmt.Errorf("[GSMArena]: no brands found in the sidebar")
	}

	progress := repositories.GetDeviceCatalogProgress()
	if progress.Mode == "refresh" && len(progress.RefreshBrands) == 0 && len(progress.PendingPages) == 0 {
		startRefreshCycle(&progress, brands)
		if err := repositories.SaveDeviceCatalogProgress(progress); err != nil {
			return err
		}
	} else if progress.Mode == "refresh" && len(progress.RefreshBrands) > 0 {
		// A persisted order means this cycle is still in progress, even if a
		// previous shutdown happened before RefreshActive was saved.
		progress.RefreshActive = true
	}
	startingProgress := progress
	var tasks []catalogPageTask
	var nextProgress models.DeviceCatalogProgress
	if progress.Mode == "refresh" {
		tasks, nextProgress = makeRefreshBatch(brands, progress, catalogPagesPerBatch)
	} else {
		tasks, nextProgress = makeCatalogBatch(brands, progress, catalogPagesPerBatch)
	}
	if len(tasks) == 0 {
		if progress.Mode == "refresh" && refreshCycleComplete(nextProgress) {
			logCatalogCycleComplete(nextProgress.CycleNewDevices)
			completeRefreshCycle(&nextProgress)
			nextProgress.CycleNewDevices = 0
			nextProgress.NextRefreshAt = time.Now().Add(5 * 24 * time.Hour)
		} else if progress.Mode == "backfill" && nextProgress.Mode == "refresh" {
			logCatalogCycleComplete(nextProgress.CycleNewDevices)
			nextProgress.CycleNewDevices = 0
			nextProgress.NextRefreshAt = time.Now().Add(5 * 24 * time.Hour)
		}
		nextProgress.NextBatchAt = nextCatalogBatchCheck(time.Now())
		return repositories.SaveDeviceCatalogProgress(nextProgress)
	}
	startingProgress.NextBatchAt = nextCatalogBatchCheck(time.Now())
	if err := repositories.SaveDeviceCatalogProgress(startingProgress); err != nil {
		return fmt.Errorf("save GSMArena batch start checkpoint: %w", err)
	}
	progress = startingProgress
	if startingProgress.Mode == "refresh" {
		progress = nextProgress
		progress.NextBatchAt = startingProgress.NextBatchAt
	}

	client := rapidhttp.GetHTTPClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type fetchedPage struct {
		index  int
		result catalogPageResult
	}
	results := make([]catalogPageResult, len(tasks))
	fetchedPages := make(chan fetchedPage, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		go func(i int, task catalogPageTask) {
			defer wg.Done()
			pageResult := catalogPageResult{}
			if task.checkpointed {
				pageResult.devices = task.checkpointDevices
				pageResult.maxPages = task.checkpointMaxPages
				pageResult.hasNew = task.checkpointHasNew
				fetchedPages <- fetchedPage{index: i, result: pageResult}
				return
			}
			pageHTML, fetchErr := fetchCatalogPage(ctx, client, catalogPageURL(task.brand, task.page))
			if fetchErr != nil {
				pageResult.err = fetchErr
				cancel()
				fetchedPages <- fetchedPage{index: i, result: pageResult}
				return
			}
			if task.page == 1 {
				pageResult.maxPages = parseCatalogLastPage(pageHTML)
			}
			pageResult.devices = parseCatalogDevices(pageHTML, task.brand.name)
			if len(pageResult.devices) == 0 {
				pageResult.err = fmt.Errorf("no devices parsed from listing page")
				cancel()
			}
			fetchedPages <- fetchedPage{index: i, result: pageResult}
		}(i, task)
	}
	go func() {
		wg.Wait()
		close(fetchedPages)
	}()

	for fetched := range fetchedPages {
		i := fetched.index
		task := tasks[i]
		results[i] = fetched.result
		if results[i].err != nil {
			continue
		}

		maxPages := results[i].maxPages
		if task.checkpointed {
			maxPages = task.checkpointMaxPages
			results[i].hasNew = task.checkpointHasNew
			results[i].newDevices = task.checkpointNewDevices
			results[i].err = repositories.MergeAllDevices(results[i].devices, time.Now())
		} else {
			results[i].hasNew, results[i].newDevices, results[i].err = repositories.MergeAllDevicesWithCheckpoint(
				results[i].devices,
				time.Now(),
				func(hasNew bool, newDevices int) error {
					if maxPages > 0 {
						progress.MaxPages[task.brand.slug] = maxPages
					}
					progress.PendingPages = append(progress.PendingPages, models.PendingCatalogPage{
						BrandSlug:  task.brand.slug,
						Page:       task.page,
						HasNew:     hasNew,
						NewDevices: newDevices,
						MaxPages:   maxPages,
						Devices:    results[i].devices,
					})
					return repositories.SaveDeviceCatalogProgress(progress)
				},
			)
		}
		if results[i].err != nil {
			continue
		}
		if maxPages > 0 {
			progress.MaxPages[task.brand.slug] = maxPages
		}
		progress.CycleNewDevices += results[i].newDevices
		if startingProgress.Mode == "refresh" {
			applyRefreshPageResult(&progress, task.brand.slug, task.page, results[i].hasNew)
		} else if startingProgress.Mode == "backfill" {
			progress.CompletedPages = appendCompletedPage(progress.CompletedPages, task.brand.slug, task.page)
		}
		removePendingPage(&progress, task.brand.slug, task.page)
		if err := repositories.SaveDeviceCatalogProgress(progress); err != nil {
			results[i].err = err
		}
	}

	// Keep page counts from completed first pages even when another request failed.
	if progress.Mode == "discover" && allBrandPagesKnown(brands, progress.MaxPages) {
		progress.Mode = "backfill"
		progress.BrandIndex = 0
		progress.Page = 0
	}
	batchErr := catalogBatchError(tasks, results)

	if startingProgress.Mode == "discover" {
		progress.BrandIndex = 0
	} else if startingProgress.Mode == "backfill" {
		if batchErr == nil {
			maxPages := progress.MaxPages
			cycleNewDevices := progress.CycleNewDevices
			progress = nextProgress
			progress.MaxPages = maxPages
			progress.CycleNewDevices = cycleNewDevices
			progress.CompletedPages = nil
			if progress.Mode == "refresh" {
				logCatalogCycleComplete(progress.CycleNewDevices)
				progress.CycleNewDevices = 0
				progress.NextRefreshAt = time.Now().Add(5 * 24 * time.Hour)
			}
		}
	} else {
		if refreshCycleComplete(progress) {
			logCatalogCycleComplete(progress.CycleNewDevices)
			completeRefreshCycle(&progress)
			progress.CycleNewDevices = 0
			progress.NextRefreshAt = time.Now().Add(5 * 24 * time.Hour)
			if err := repositories.SaveDeviceCatalogProgress(progress); err != nil && len(results) > 0 {
				results[len(results)-1].err = err
			}
		}
	}
	if batchErr != nil {
		switch {
		case progress.RetryAttempt:
			progress.RetryAttempt = false
			progress.RetryPending = false
			progress.RetryAt = time.Now().Add(5 * 24 * time.Hour)
		case isCatalog429(batchErr):
			progress.RetryPending = true
			progress.RetryAt = time.Now().Add(6 * time.Hour)
		}
	}
	progress.NextBatchAt = startingProgress.NextBatchAt
	if err := repositories.SaveDeviceCatalogProgress(progress); err != nil {
		return fmt.Errorf("save GSMArena catalog progress: %w", err)
	}
	if batchErr != nil {
		return batchErr
	}
	return nil
}

// initializeEmptyDeviceCatalog uses GSMArena's autocomplete snapshot only for
// the first population. Subsequent updates use the resumable catalog batches.
func initializeEmptyDeviceCatalog() error {
	devices, _, found := repositories.GetAllDevices()
	if found && len(devices) > 0 {
		return nil
	}

	devices, err := GetAllDevices()
	if err != nil {
		return fmt.Errorf("initialize empty GSMArena catalog with autocomplete: %w", err)
	}
	if len(devices) == 0 {
		return fmt.Errorf("initialize empty GSMArena catalog with autocomplete: no devices returned")
	}
	if err := repositories.MergeAllDevices(devices, time.Now()); err != nil {
		return fmt.Errorf("save initial GSMArena autocomplete catalog: %w", err)
	}
	logrus.Infof("Initialized empty GSMArena catalog with %d autocomplete devices", len(devices))
	return nil
}

func catalogBatchError(tasks []catalogPageTask, results []catalogPageResult) error {
	for i, result := range results {
		if result.err != nil && isCatalog429(result.err) {
			return fmt.Errorf("GSMArena %s page %d: %w", tasks[i].brand.name, tasks[i].page, result.err)
		}
	}
	for i, result := range results {
		if result.err != nil {
			return fmt.Errorf("GSMArena %s page %d: %w", tasks[i].brand.name, tasks[i].page, result.err)
		}
	}
	return nil
}

func parseCatalogBrands(home string) ([]catalogBrand, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(home))
	if err != nil {
		return nil, err
	}
	var brands []catalogBrand
	doc.Find(".brandmenu-v2 a").Each(func(_ int, link *goquery.Selection) {
		href, ok := link.Attr("href")
		if !ok {
			return
		}
		matches := catalogBrandURL.FindStringSubmatch(strings.TrimPrefix(href, "/"))
		if len(matches) != 3 {
			return
		}
		brands = append(brands, catalogBrand{
			name: strings.TrimSpace(link.Text()),
			slug: matches[1],
			id:   matches[2],
			url:  canonicalBrandURL(href),
		})
	})
	return brands, nil
}

func catalogPageURL(brand catalogBrand, page int) string {
	if page <= 1 {
		return brand.url
	}
	return fmt.Sprintf("https://www.gsmarena.com/%s-phones-f-%s-0-p%d.php", brand.slug, brand.id, page)
}

func fetchCatalogPage(ctx context.Context, client *http.Client, pageURL string) (string, error) {
	response, err := rapidhttp.Request(client, rapidhttp.HTTPStruct{
		Method:  http.MethodGet,
		URL:     pageURL,
		Headers: GSMArenaHeaders,
		Context: ctx,
	})
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusTooManyRequests {
			return "", fmt.Errorf("[TooManyRequests]: %s (429)", pageURL)
		}
		return "", fmt.Errorf("HTTP %d: %s", response.StatusCode, pageURL)
	}
	if isTurnstilePage(string(body)) {
		return "", fmt.Errorf("[GSMArena]: request blocked by Turnstile verification")
	}
	return string(body), nil
}

func isCatalog429(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "[TooManyRequests]") || strings.Contains(err.Error(), "(429)"))
}

func nextCatalogBatchCheck(now time.Time) time.Time {
	return now.Truncate(30 * time.Minute).Add(30 * time.Minute)
}

func parseCatalogLastPage(pageHTML string) int {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(pageHTML))
	if err != nil {
		return 1
	}
	last := 1
	doc.Find(".nav-pages a, .nav-pages strong").Each(func(_ int, item *goquery.Selection) {
		var page int
		fmt.Sscanf(strings.TrimSpace(item.Text()), "%d", &page)
		if page > last {
			last = page
		}
	})
	return last
}

func parseCatalogDevices(pageHTML, brand string) []models.DeviceSearchResult {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(pageHTML))
	if err != nil {
		return nil
	}
	var devices []models.DeviceSearchResult
	doc.Find(".makers li a").Each(func(_ int, link *goquery.Selection) {
		href, ok := link.Attr("href")
		if !ok {
			return
		}
		idMatch := regexp.MustCompile(`-(\d+)\.php$`).FindStringSubmatch(href)
		if len(idMatch) != 2 {
			return
		}
		name := strings.TrimSpace(link.Find("strong").First().Text())
		if name == "" {
			name = strings.TrimSpace(link.Text())
		}
		baseName := strings.TrimSpace(brand + " " + name)
		image, _ := link.Find("img").First().Attr("src")
		if strings.HasPrefix(image, "//") {
			image = "https:" + image
		} else if strings.HasPrefix(image, "/") {
			image = "https://www.gsmarena.com" + image
		}
		description, _ := link.Find("img").First().Attr("title")
		devices = append(devices, models.DeviceSearchResult{
			ID:          fmt.Sprintf("%s-%s", slugSanitizer.ReplaceAllString(strings.ToLower(baseName), "_"), idMatch[1]),
			Name:        baseName,
			Image:       image,
			Description: description,
		})
	})
	return devices
}

func makeCatalogBatch(brands []catalogBrand, progress models.DeviceCatalogProgress, limit int) ([]catalogPageTask, models.DeviceCatalogProgress) {
	var tasks []catalogPageTask
	if limit <= 0 {
		return tasks, progress
	}
	if len(progress.PendingPages) > 0 {
		brandBySlug := make(map[string]catalogBrand, len(brands))
		brandIndexBySlug := make(map[string]int, len(brands))
		for i, brand := range brands {
			brandBySlug[brand.slug] = brand
			brandIndexBySlug[brand.slug] = i
		}
		pendingPages := make([]models.PendingCatalogPage, 0, len(progress.PendingPages))
		for _, pending := range progress.PendingPages {
			brand, found := brandBySlug[pending.BrandSlug]
			if !found {
				continue
			}
			if len(tasks) >= limit {
				pendingPages = append(pendingPages, pending)
				continue
			}
			pendingPages = append(pendingPages, pending)
			tasks = append(tasks, catalogPageTask{
				brand:                brand,
				brandIndex:           brandIndexBySlug[pending.BrandSlug],
				page:                 pending.Page,
				checkpointed:         true,
				checkpointHasNew:     pending.HasNew,
				checkpointNewDevices: pending.NewDevices,
				checkpointMaxPages:   pending.MaxPages,
				checkpointDevices:    pending.Devices,
			})
		}
		progress.PendingPages = pendingPages
		return tasks, progress
	}
	switch progress.Mode {
	case "discover":
		for i, brand := range brands {
			if _, known := progress.MaxPages[brand.slug]; known {
				continue
			}
			tasks = append(tasks, catalogPageTask{brand: brand, brandIndex: i, page: 1})
			progress.BrandIndex = i + 1
			if len(tasks) == limit {
				break
			}
		}
		if len(tasks) == 0 {
			progress.Mode = "backfill"
			progress.BrandIndex = 0
			progress.Page = 0
		}
	case "backfill":
		for len(tasks) < limit && progress.BrandIndex < len(brands) {
			brand := brands[progress.BrandIndex]
			if progress.Page == 0 {
				progress.Page = progress.MaxPages[brand.slug]
			}
			if progress.Page < 2 {
				progress.BrandIndex++
				progress.Page = 0
				continue
			}
			if completedCatalogPage(progress.CompletedPages, brand.slug, progress.Page) {
				progress.Page--
				continue
			}
			tasks = append(tasks, catalogPageTask{brand: brand, brandIndex: progress.BrandIndex, page: progress.Page})
			progress.Page--
		}
		if progress.BrandIndex >= len(brands) {
			progress.Mode = "refresh"
			progress.BrandIndex = 0
			progress.Page = 1
			progress.RefreshActive = false
		}
	}
	return tasks, progress
}

func allBrandPagesKnown(brands []catalogBrand, maxPages map[string]int) bool {
	for _, brand := range brands {
		if maxPages[brand.slug] < 1 {
			return false
		}
	}
	return true
}

func startRefreshCycle(progress *models.DeviceCatalogProgress, brands []catalogBrand) {
	currentOrder := make([]string, len(brands))
	for i, brand := range brands {
		currentOrder[i] = brand.slug
	}
	for len(currentOrder) > 1 {
		rand.Shuffle(len(currentOrder), func(i, j int) {
			currentOrder[i], currentOrder[j] = currentOrder[j], currentOrder[i]
		})
		if !sameBrandOrder(currentOrder, progress.PreviousRefreshOrder) {
			break
		}
		currentOrder = append(currentOrder[1:], currentOrder[0])
	}
	progress.RefreshBrands = currentOrder
	progress.RefreshPageByBrand = make(map[string]int, len(brands))
	progress.RefreshDoneBrands = nil
	for _, brand := range brands {
		progress.RefreshPageByBrand[brand.slug] = 1
	}
	progress.RefreshActive = true
	progress.BrandIndex = 0
	progress.Page = 1
}

func sameBrandOrder(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func makeRefreshBatch(brands []catalogBrand, progress models.DeviceCatalogProgress, limit int) ([]catalogPageTask, models.DeviceCatalogProgress) {
	brandBySlug := make(map[string]catalogBrand, len(brands))
	brandIndexBySlug := make(map[string]int, len(brands))
	for i, brand := range brands {
		brandBySlug[brand.slug] = brand
		brandIndexBySlug[brand.slug] = i
	}
	var tasks []catalogPageTask
	if len(progress.PendingPages) > 0 {
		pendingPages := make([]models.PendingCatalogPage, 0, len(progress.PendingPages))
		for _, pending := range progress.PendingPages {
			if len(tasks) >= limit {
				pendingPages = append(pendingPages, pending)
				continue
			}
			brand, found := brandBySlug[pending.BrandSlug]
			if !found {
				markRefreshBrandDone(&progress, pending.BrandSlug)
				continue
			}
			pendingPages = append(pendingPages, pending)
			tasks = append(tasks, catalogPageTask{
				brand:                brand,
				brandIndex:           brandIndexBySlug[pending.BrandSlug],
				page:                 pending.Page,
				checkpointed:         true,
				checkpointHasNew:     pending.HasNew,
				checkpointNewDevices: pending.NewDevices,
				checkpointMaxPages:   pending.MaxPages,
				checkpointDevices:    pending.Devices,
			})
		}
		progress.PendingPages = pendingPages
		return tasks, progress
	}
	for _, slug := range progress.RefreshBrands {
		if len(tasks) >= limit || containsBrand(progress.RefreshDoneBrands, slug) {
			continue
		}
		brand, found := brandBySlug[slug]
		if !found {
			progress.RefreshDoneBrands = append(progress.RefreshDoneBrands, slug)
			continue
		}
		page := progress.RefreshPageByBrand[slug]
		if page < 1 {
			page = 1
			progress.RefreshPageByBrand[slug] = page
		}
		if maxPages := progress.MaxPages[slug]; maxPages > 0 && page > maxPages {
			markRefreshBrandDone(&progress, slug)
			continue
		}
		tasks = append(tasks, catalogPageTask{
			brand:      brand,
			brandIndex: brandIndexBySlug[slug],
			page:       page,
		})
	}
	return tasks, progress
}

func markRefreshBrandDone(progress *models.DeviceCatalogProgress, slug string) {
	if containsBrand(progress.RefreshDoneBrands, slug) {
		return
	}
	progress.RefreshDoneBrands = append(progress.RefreshDoneBrands, slug)
}

func applyRefreshPageResult(progress *models.DeviceCatalogProgress, slug string, page int, hasNew bool) {
	if !hasNew {
		markRefreshBrandDone(progress, slug)
		return
	}
	if page+1 > progress.MaxPages[slug] {
		markRefreshBrandDone(progress, slug)
		return
	}
	progress.RefreshPageByBrand[slug] = page + 1
}

func removePendingPage(progress *models.DeviceCatalogProgress, slug string, page int) {
	filtered := progress.PendingPages[:0]
	for _, pending := range progress.PendingPages {
		if pending.BrandSlug == slug && pending.Page == page {
			continue
		}
		filtered = append(filtered, pending)
	}
	progress.PendingPages = filtered
}

func appendCompletedPage(pages []models.CompletedCatalogPage, slug string, page int) []models.CompletedCatalogPage {
	if completedCatalogPage(pages, slug, page) {
		return pages
	}
	return append(pages, models.CompletedCatalogPage{BrandSlug: slug, Page: page})
}

func completedCatalogPage(pages []models.CompletedCatalogPage, slug string, page int) bool {
	for _, completed := range pages {
		if completed.BrandSlug == slug && completed.Page == page {
			return true
		}
	}
	return false
}

func containsBrand(brands []string, target string) bool {
	for _, brand := range brands {
		if brand == target {
			return true
		}
	}
	return false
}

func refreshCycleComplete(progress models.DeviceCatalogProgress) bool {
	return len(progress.RefreshDoneBrands) >= len(progress.RefreshBrands)
}

func completeRefreshCycle(progress *models.DeviceCatalogProgress) {
	progress.RefreshActive = false
	progress.PreviousRefreshOrder = append([]string(nil), progress.RefreshBrands...)
	progress.RefreshBrands = nil
	progress.RefreshPageByBrand = make(map[string]int)
	progress.RefreshDoneBrands = nil
	progress.PendingPages = nil
}

func logCatalogCycleComplete(newDevices int) {
	logrus.Infof("GSMArena catalog update complete: %d new devices added", newDevices)
}

// canonicalBrandURL keeps relative links from the sidebar rooted at GSMArena.
func canonicalBrandURL(href string) string {
	return "https://www.gsmarena.com/" + strings.TrimPrefix(href, "/")
}
