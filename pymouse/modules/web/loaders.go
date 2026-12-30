package web

import (
	"regexp"

	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"

	th "github.com/mymmrac/telego/telegohandler"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Control.RegisterModule("web", "Web", true, middlewares.Control.WithCommands(
		"ip", "ipinfo", "url", "whois",
	))
	middlewares.Help.RegisterHelp("Web")

	ipCommand := th.Or(
		telegram.Command("ip", bS.Client.Username()),
		telegram.Command("ipinfo", bS.Client.Username()),
	)
	bS.Handler.Handle(IPInfo, th.And(ipCommand, telegram.DisableAbleHandle("web", "ip")))
	bS.Handler.Handle(URLNormalize, th.And(
		telegram.Command("url", bS.Client.Username()),
		telegram.DisableAbleHandle("web", "url"),
	))
	bS.Handler.Handle(Whois, th.And(
		telegram.Command("whois", bS.Client.Username()),
		telegram.DisableAbleHandle("web", "whois"),
	))
	bS.Handler.Handle(IPInfoCallback, th.CallbackDataMatches(regexp.MustCompile(`^web_ip:`)))
}
