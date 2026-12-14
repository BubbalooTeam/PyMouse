package android

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"
	"pymouse/pymouse/modules/android/devices"
	"pymouse/pymouse/modules/android/lineageos"
	"pymouse/pymouse/modules/android/magisk"
	"pymouse/pymouse/modules/android/twrp"
	"regexp"

	"github.com/mymmrac/telego/telegohandler"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Control.RegisterModule("android", "Android", true,
		middlewares.Control.WithSubmodules(
			middlewares.Control.Submodule("LineageOS", middlewares.Control.WithCommands("los", "lineageos")),
			middlewares.Control.Submodule("Magisk", middlewares.Control.WithCommands("magisk")),
			middlewares.Control.Submodule("TWRP", middlewares.Control.WithCommands("twrp")),
			middlewares.Control.Submodule("Variants", middlewares.Control.WithCommands("variants")),
		),
		middlewares.Control.WithCommands("whatis"),
	)

	middlewares.Help.RegisterHelp("Android", middlewares.Help.WithSubmodules("LineageOS", "Magisk", "TWRP", "Variants"))

	// WhatIs Handlers
	bS.Handler.Handle(devices.Variants,
		telegohandler.And(telegram.Command("variants", bS.Client.Username()), telegram.DisableAbleHandle("android", "variants.variants")))
	bS.Handler.Handle(devices.WhatIs,
		telegohandler.And(telegram.Command("whatis", bS.Client.Username()), telegram.DisableAbleHandle("android", "whatis")))
	bS.Handler.Handle(magisk.MagiskHandler,
		telegohandler.And(telegram.Command("magisk", bS.Client.Username()), telegram.DisableAbleHandle("android", "magisk.magisk")))
	bS.Handler.Handle(lineageos.LineageOSHandler,
		telegohandler.Or(
			telegohandler.And(telegram.Command("los", bS.Client.Username()), telegram.DisableAbleHandle("android", "lineageos.los")),
			telegohandler.And(telegram.Command("lineageos", bS.Client.Username()), telegram.DisableAbleHandle("android", "lineageos.lineageos")),
		))
	bS.Handler.Handle(
		magisk.MagiskVariantCallbackHandler,
		telegohandler.And(telegohandler.CallbackDataMatches(regexp.MustCompile(`^magisk_variant\|.*$`)), telegram.DisableAbleHandle("android", "magisk.magisk")),
	)
	bS.Handler.Handle(
		lineageos.LineageOSPageCallbackHandler,
		telegohandler.And(telegohandler.CallbackDataMatches(regexp.MustCompile(`^lineageos_page\|.*$`)), telegram.DisableAbleHandle("android", "lineageos.lineageos")),
	)
	bS.Handler.Handle(twrp.TWRPHandler,
		telegohandler.And(telegram.Command("twrp", bS.Client.Username()), telegram.DisableAbleHandle("android", "twrp.twrp")))
	bS.Handler.Handle(
		twrp.TWRPPageCallbackHandler,
		telegohandler.And(telegohandler.CallbackDataMatches(regexp.MustCompile(`^twrp_page\|.*$`)), telegram.DisableAbleHandle("android", "twrp.twrp")),
	)
}
