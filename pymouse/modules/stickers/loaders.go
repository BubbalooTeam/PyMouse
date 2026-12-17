package stickers

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"
	"regexp"

	th "github.com/mymmrac/telego/telegohandler"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Control.RegisterModule("stickers", "Stickers", true, middlewares.Control.WithCommands(
		"steal", "kang", "stealpack", "kangpack", "getsticker", "delsticker", "mypacks", "switch", "delpack",
	))
	middlewares.Help.RegisterHelp("Stickers")

	stealCommand := th.Or(
		telegram.Command("steal", bS.Client.Username()),
		telegram.Command("kang", bS.Client.Username()),
	)
	bS.Handler.Handle(Steal, th.And(stealCommand, telegram.DisableAbleHandle("stickers", "steal")))

	stealPackCommand := th.Or(
		telegram.Command("stealpack", bS.Client.Username()),
		telegram.Command("kangpack", bS.Client.Username()),
	)
	bS.Handler.Handle(StealPack, th.And(stealPackCommand, telegram.DisableAbleHandle("stickers", "stealpack")))
	bS.Handler.Handle(GetSticker, th.And(
		telegram.Command("getsticker", bS.Client.Username()),
		telegram.DisableAbleHandle("stickers", "getsticker"),
	))
	bS.Handler.Handle(DelSticker, th.And(
		telegram.Command("delsticker", bS.Client.Username()),
		telegram.DisableAbleHandle("stickers", "delsticker"),
	))
	bS.Handler.Handle(MyPacks, th.And(
		telegram.Command("mypacks", bS.Client.Username()),
		telegram.DisableAbleHandle("stickers", "mypacks"),
	))
	bS.Handler.Handle(Switch, th.And(
		telegram.Command("switch", bS.Client.Username()),
		telegram.DisableAbleHandle("stickers", "switch"),
	))
	bS.Handler.Handle(SwitchCallback, th.CallbackDataMatches(
		regexp.MustCompile(`^StickerSwitch\|\d+\|\d+$`),
	))
	bS.Handler.Handle(StealPackChoiceCallback, th.CallbackDataMatches(
		regexp.MustCompile(`^StickerPackChoice\|\d+\|[a-f0-9]+\|(split|new)$`),
	))
	bS.Handler.Handle(StealPackChoiceCallback, th.CallbackDataMatches(
		regexp.MustCompile(`^StickerPackChoice\|\d+\|[a-f0-9]+\|packs$`),
	))
	bS.Handler.Handle(StealPackChoiceCallback, th.CallbackDataMatches(
		regexp.MustCompile(`^StickerPackUse\|\d+\|[a-f0-9]+\|\d+$`),
	))
	bS.Handler.Handle(DelPack, th.And(
		telegram.Command("delpack", bS.Client.Username()),
		telegram.DisableAbleHandle("stickers", "delpack"),
	))
}
