package miscellaneous

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"
	"pymouse/pymouse/modules/miscellaneous/gsmarena"
	"pymouse/pymouse/modules/miscellaneous/translator"
	"pymouse/pymouse/modules/miscellaneous/upload"
	"pymouse/pymouse/modules/miscellaneous/weather"
	"regexp"

	th "github.com/mymmrac/telego/telegohandler"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Control.RegisterModule("miscellaneous", "Miscellaneous", true)
	for _, submodule := range []string{"GSMArena", "Translator", "Upload", "Weather"} {
		middlewares.Control.RegisterSubmodule("miscellaneous", submodule, submodule, true)
	}
	middlewares.Control.RegisterSubmoduleCommand("miscellaneous", "GSMArena", "d", "/d", true)
	middlewares.Control.RegisterSubmoduleCommand("miscellaneous", "Translator", "tr", "/tr", true)
	middlewares.Control.RegisterSubmoduleCommand("miscellaneous", "Upload", "upload", "/upload", true)
	middlewares.Control.RegisterSubmoduleCommand("miscellaneous", "Weather", "weather", "/weather", true)
	middlewares.Help.RegisterHelp("Miscellaneous", middlewares.Help.WithSubmodules("GSMArena", "Translator", "Upload", "Weather"))
	// GSMArena Handlers
	bS.Handler.Handle(gsmarena.DeviceSearch, th.And(telegram.Command("d", bS.Client.Username()), telegram.DisableAbleHandle("miscellaneous", "gsmarena.d")))
	bS.Handler.Handle(gsmarena.DeviceSearchPagination, th.And(th.CallbackDataMatches(regexp.MustCompile(`^gsm_page\|(.*)$`)), telegram.DisableAbleHandle("miscellaneous", "gsmarena.d")))
	bS.Handler.Handle(gsmarena.DeviceSearchSelect, th.And(th.CallbackDataMatches(regexp.MustCompile(`^d\|(.*)$`)), telegram.DisableAbleHandle("miscellaneous", "gsmarena.d")))
	// Translator Handlers
	bS.Handler.Handle(translator.Translate, th.And(telegram.Command("tr", bS.Client.Username()), telegram.DisableAbleHandle("miscellaneous", "translator.tr")))
	// Upload Handlers
	bS.Handler.Handle(upload.Upload, th.And(telegram.Command("upload", bS.Client.Username()), telegram.DisableAbleHandle("miscellaneous", "upload.upload")))
	// Weather Handlers
	bS.Handler.Handle(weather.WeatherHandler, th.And(telegram.Command("weather", bS.Client.Username()), telegram.DisableAbleHandle("miscellaneous", "weather.weather")))
}
