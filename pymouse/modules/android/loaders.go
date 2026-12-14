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
	middlewares.Control.RegisterModule("android", "Android", true)
	for _, submodule := range []string{"LineageOS", "Magisk", "TWRP", "Variants"} {
		middlewares.Control.RegisterSubmodule("android", submodule, submodule, true)
	}
	for _, command := range []string{"los", "lineageos"} {
		middlewares.Control.RegisterSubmoduleCommand("android", "LineageOS", command, "/"+command, true)
	}
	middlewares.Control.RegisterSubmoduleCommand("android", "Magisk", "magisk", "/magisk", true)
	middlewares.Control.RegisterSubmoduleCommand("android", "TWRP", "twrp", "/twrp", true)
	middlewares.Control.RegisterSubmoduleCommand("android", "Variants", "variants", "/variants", true)
	middlewares.Control.RegisterCommand("android", "whatis", "/whatis", true)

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
