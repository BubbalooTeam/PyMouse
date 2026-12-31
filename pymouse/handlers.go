package pymouse

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/middlewares"
	"pymouse/pymouse/modules/afk"
	"pymouse/pymouse/modules/android"
	"pymouse/pymouse/modules/checkers"
	"pymouse/pymouse/modules/experiments"
	"pymouse/pymouse/modules/lastfm"
	"pymouse/pymouse/modules/listenbrainz"
	"pymouse/pymouse/modules/medias"
	"pymouse/pymouse/modules/miscellaneous"
	"pymouse/pymouse/modules/miscellaneous/bigben"
	"pymouse/pymouse/modules/miscellaneous/gsmarena"
	"pymouse/pymouse/modules/pm_menu"
	"pymouse/pymouse/modules/statsfm"
	"pymouse/pymouse/modules/stickers"
	"pymouse/pymouse/modules/sudoers"
	"pymouse/pymouse/modules/web"
	"sort"
	"strings"

	"sync"

	"github.com/sirupsen/logrus"
)

var (
	packageLoadersMutex sync.Mutex
	packageLoaders      = map[string]func(*client.BotStruct){
		"afk":           afk.LoadModule,
		"android":       android.LoadModule,
		"checkers":      checkers.LoadModule,
		"experiments":   experiments.LoadModule,
		"lastfm":        lastfm.LoadModule,
		"listenbrainz":  listenbrainz.LoadModule,
		"medias":        medias.LoadModule,
		"miscellaneous": miscellaneous.LoadModule,
		"pm_menu":       pm_menu.LoadModule,
		"stickers":      stickers.LoadModule,
		"statsfm":       statsfm.LoadModule,
		"sudoers":       sudoers.LoadModules,
		"web":           web.LoadModule,
	}
)

func Register(bS *client.BotStruct) {
	refreshDeviceCatalog := func() {
		middlewares.RefreshDeviceCatalogBatch(gsmarena.UpdateDeviceCatalogBatch)
	}
	refreshDeviceSpecs := func() {
		middlewares.RefreshDeviceSpecsBatch(gsmarena.UpdateDeviceSpecsBatch)
	}
	if err := middlewares.StartDeviceScheduler(refreshDeviceCatalog, refreshDeviceSpecs); err != nil {
		logrus.Errorf("Failed to start GSMArena device batch scheduler: %v", err)
	}
	go middlewares.ResumeDeviceCatalogBatch(gsmarena.UpdateDeviceCatalogBatch)

	var wg sync.WaitGroup
	done := make(chan struct{}, len(packageLoaders))
	moduleNames := make([]string, 0, len(packageLoaders))

	sortedModules := make([]string, 0, len(packageLoaders))
	for module := range packageLoaders {
		sortedModules = append(sortedModules, module)
	}
	sort.Strings(sortedModules)

	for _, module := range sortedModules {
		wg.Add(1)
		go func(moduleName string, moduleLoader func(*client.BotStruct)) {
			defer wg.Done()
			packageLoadersMutex.Lock()
			defer packageLoadersMutex.Unlock()
			moduleLoader(bS)
			done <- struct{}{}
			moduleNames = append(moduleNames, moduleName)
		}(module, packageLoaders[module])
	}
	go func() {
		wg.Wait()
		close(done)
	}()

	for range done {
	}

	joinedModuleNames := strings.Join(moduleNames, ", ")

	logrus.Infof("Modules Loaded: %s", joinedModuleNames)
}

func StopSchedulers() {
	bigben.StopScheduler()
	middlewares.StopDeviceCatalogScheduler()
}
