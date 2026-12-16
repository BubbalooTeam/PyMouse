package experiments

import (
	"fmt"
	"strconv"
	"strings"

	"pymouse/pymouse/database/repositories"
	exp "pymouse/pymouse/helpers/experiments"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/utils"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

// ExperimentHandler is the hidden /experiment command. The values are stored
// in the user's document (settings.experiments).
//
//	/experiment {key} {value}   sets an experiment (0..N, true/false, on/off,
//	                            or "default" to drop the user's value)
//	/experiment reset           drops all of the user's experiment values
//
// Anything else (unknown experiment, invalid value, missing arguments) gets
// no answer at all, so the command does not reveal itself.
func ExperimentHandler(ctx *telegohandler.Context, update telego.Update) error {
	msg := update.Message
	if msg == nil || msg.From == nil {
		return nil
	}
	userID := msg.From.ID
	args := strings.Fields(utils.GetArgs(update))

	reply := func(text string) error {
		_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            text,
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return err
	}
	l := i18n.Locale(msg.Chat)

	if len(args) == 1 && strings.EqualFold(args[0], "reset") {
		if err := repositories.ResetUserExperiments(userID); err != nil {
			logrus.Error(err)
			return reply(l("experiments.reset-failed"))
		}
		return reply(l("experiments.reset"))
	}

	if len(args) != 2 {
		return nil
	}
	e, ok := exp.Get(strings.ToLower(args[0]))
	if !ok {
		return nil
	}

	raw := strings.ToLower(args[1])
	var (
		value int
		err   error
	)
	if raw == "default" {
		value = e.Default
		err = repositories.ResetUserExperiment(userID, e.Key)
	} else {
		if value, ok = parseValue(e, raw); !ok {
			return nil
		}
		err = repositories.SetUserExperiment(userID, e.Key, value)
	}
	if err != nil {
		logrus.Error(err)
		return reply(fmt.Sprintf(l("experiments.not-saved"), e.Key))
	}
	return reply(fmt.Sprintf(l("experiments.saved"), e.Key, valueLabel(e, value)))
}

// parseValue accepts an integer in range, or a boolean word (true/false,
// on/off, yes/no). "true" is only valid for boolean experiments, since a
// variant experiment needs to know which variant.
func parseValue(e exp.Experiment, raw string) (int, bool) {
	switch raw {
	case "false", "off", "no", "disable", "disabled":
		return 0, true
	case "true", "on", "yes", "enable", "enabled":
		if e.Kind == exp.KindBoolean {
			return 1, true
		}
		return 0, false
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 || value > e.MaxValue() {
		return 0, false
	}
	return value, true
}

func valueLabel(e exp.Experiment, value int) string {
	return fmt.Sprintf("<code>%d</code> (%s)", value, e.ValueName(value))
}
