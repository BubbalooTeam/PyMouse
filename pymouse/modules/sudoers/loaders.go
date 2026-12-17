package sudoers

import (
	"regexp"

	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/modules/sudoers/broadcast"
	"pymouse/pymouse/modules/sudoers/eval"
	"pymouse/pymouse/modules/sudoers/speedtst"
	updater "pymouse/pymouse/modules/sudoers/update"

	"github.com/mymmrac/telego/telegohandler"
)

func LoadModules(bS *client.BotStruct) {
	bS.Handler.Handle(
		speedtst.SpeedTestMessage,
		telegohandler.And(
			telegram.Command("speedtest", bS.Client.Username()),
			telegram.IsDeveloper(),
		),
	)
	bS.Handler.Handle(eval.Handler, telegohandler.And(telegram.Command("eval", bS.Client.Username()), telegram.IsDeveloper()))
	bS.Handler.Handle(updater.Handler, telegohandler.And(
		telegohandler.Or(telegram.Command("update", bS.Client.Username()), telegram.Command("up", bS.Client.Username())),
		telegram.IsDeveloper(),
	))
	bS.Handler.Handle(broadcast.Handler, telegohandler.And(
		telegohandler.Or(telegram.Command("bc", bS.Client.Username()),
			telegram.Command("broadcast", bS.Client.Username())),
		telegram.IsDeveloper(),
	))
	bS.Handler.Handle(broadcast.Callback, telegohandler.And(
		telegohandler.CallbackDataMatches(regexp.MustCompile(`^sudo-bc\|(groups|users|all|cancel)\|[a-f0-9-]+$`)),
		telegram.IsDeveloper(),
	))
}
