package experiments

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
)

// LoadModule registers /experiment. It is intentionally not listed in /help.
func LoadModule(bS *client.BotStruct) {
	bS.Handler.Handle(ExperimentHandler, telegram.Command("experiment", bS.Client.Username()))
}
