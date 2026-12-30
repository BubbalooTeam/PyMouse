package miscellaneous

import (
	"regexp"

	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"
	"pymouse/pymouse/modules/miscellaneous/bigben"
	"pymouse/pymouse/modules/miscellaneous/gsmarena"
	"pymouse/pymouse/modules/miscellaneous/translator"
	"pymouse/pymouse/modules/miscellaneous/upload"
	"pymouse/pymouse/modules/miscellaneous/weather"

	th "github.com/mymmrac/telego/telegohandler"
	"github.com/sirupsen/logrus"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Control.RegisterModule("miscellaneous", "Miscellaneous", true,
		middlewares.Control.WithSubmodules(
			middlewares.Control.Submodule("GSMArena", middlewares.Control.WithCommands("d")),
			middlewares.Control.Submodule("Translator", middlewares.Control.WithCommands("tr")),
			middlewares.Control.Submodule("Upload", middlewares.Control.WithCommands("upload")),
			middlewares.Control.Submodule("Weather", middlewares.Control.WithCommands("weather")),
			middlewares.Control.Submodule("BIG BEN", false, middlewares.Control.Resource("BIG BEN", true)),
		),
	)
	middlewares.Help.RegisterHelp("Miscellaneous", middlewares.Help.WithSubmodules("GSMArena", "Translator", "Upload", "Weather", "BIG BEN"))

	if err := bigben.StartScheduler(bS.Client); err != nil {
		logrus.Errorf("Failed to start BIG BEN scheduler: %v", err)
	}
	// GSMArena Handlers
	bS.Handler.Handle(gsmarena.DeviceSearch, th.And(telegram.Command("d", bS.Client.Username()), telegram.DisableAbleHandle("miscellaneous", "gsmarena.d")))
	bS.Handler.Handle(gsmarena.DeviceSearchPagination, th.And(th.CallbackDataMatches(regexp.MustCompile(`^gsm_page\|(.*)$`)), telegram.DisableAbleHandle("miscellaneous", "gsmarena.d")))
	bS.Handler.Handle(gsmarena.DeviceSearchSelect, th.And(th.CallbackDataMatches(regexp.MustCompile(`^d\|(.*)$`)), telegram.DisableAbleHandle("miscellaneous", "gsmarena.d")))
	// Translator Handlers
	bS.Handler.Handle(translator.Translate, th.And(telegram.Command("tr", bS.Client.Username()), telegram.DisableAbleHandle("miscellaneous", "translator.tr")))
	// Upload Handlers
	bS.Handler.Handle(upload.Upload, th.And(telegram.Command("upload", bS.Client.Username()), telegram.DisableAbleHandle("miscellaneous", "upload.upload")))
	// Weather Handlers
	bS.Handler.Handle(
		weather.WeatherHandler, th.And(
			th.Or(
				telegram.Command("weather", bS.Client.Username()),
				telegram.Command("clima", bS.Client.Username()),
			),
			telegram.DisableAbleHandle("miscellaneous", "weather.weather"),
		),
	)
	bS.Handler.Handle(weather.WeatherExtendCallback, th.And(th.CallbackDataMatches(regexp.MustCompile(`^weather\|extend\|(.*)$`)), telegram.DisableAbleHandle("miscellaneous", "weather.weather")))
	bS.Handler.Handle(weather.WeatherSaveLocationCallback, th.And(th.CallbackDataMatches(regexp.MustCompile(`^weather\|save\|(.*)$`)), telegram.DisableAbleHandle("miscellaneous", "weather.weather")))
	// BIG BEN Handlers
	bS.Handler.Handle(bigben.BigBenHandler, telegram.Command("bigben", bS.Client.Username()))
	bS.Handler.Handle(bigben.BigBenMenuCallback, th.CallbackDataMatches(regexp.MustCompile(`^BigBenMenu\|.*$`)))
}
