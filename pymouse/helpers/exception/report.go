package exception

import (
	"crypto/rand"
	"fmt"
	"pymouse/pymouse/config"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

func ID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "UNKNOWN"
	}
	return fmt.Sprintf("%X", b)
}

func Report(ctx *telegohandler.Context, update telego.Update, err error) error {
	id := ID()
	var userID int64
	if update.Message != nil {
		userID = update.Message.From.ID
	}
	logrus.WithError(err).Errorf("exceptionid=%s command=%s user_id=%d", id, command(update), userID)
	_, sendErr := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID: telegoutil.ID(config.LogChannelID),
		Text:   fmt.Sprintf("exceptionid=%s command=%s error=%v", id, command(update), err),
	})
	if sendErr != nil {
		logrus.WithError(sendErr).Errorf("exceptionid=%s failed to send log channel report", id)
	}
	// No message to reply into (e.g. a future callback-query/inline caller):
	// the admin log channel already has the details above.
	if update.Message == nil {
		return sendErr
	}
	_, sendErr = ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID: telegoutil.ID(update.Message.Chat.ID),
		Text:   fmt.Sprintf("something went wrong! create an issue about this on the github repository, %s", id),
	})
	return sendErr
}

func command(update telego.Update) string {
	if update.Message == nil {
		return "unknown"
	}
	return update.Message.Text
}
