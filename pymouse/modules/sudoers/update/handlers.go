package update

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

func Handler(ctx *telegohandler.Context, update telego.Update) error {
	msg := update.Message
	status, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID: telegoutil.ID(msg.Chat.ID), Text: "<b>Updating...</b>", ParseMode: telego.ModeHTML,
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	if err != nil {
		return err
	}

	workdir, err := os.Getwd()
	if err != nil {
		_, editErr := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(msg.Chat.ID), MessageID: status.MessageID,
			Text: problemText(err.Error()), ParseMode: telego.ModeHTML,
		})
		return editErr
	}
	previousRevision, err := runCommand(ctx, workdir, "git", "rev-parse", "HEAD")
	if err != nil {
		_, editErr := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(msg.Chat.ID), MessageID: status.MessageID,
			Text: problemText(previousRevision + "\n" + err.Error()), ParseMode: telego.ModeHTML,
		})
		return editErr
	}
	pullOutput, err := runCommand(ctx, workdir, "git", "pull")
	if err != nil {
		_, editErr := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(msg.Chat.ID), MessageID: status.MessageID,
			Text: problemText(pullOutput + "\n" + err.Error()), ParseMode: telego.ModeHTML,
		})
		return editErr
	}
	currentRevision, err := runCommand(ctx, workdir, "git", "rev-parse", "HEAD")
	if err != nil {
		_, editErr := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(msg.Chat.ID), MessageID: status.MessageID,
			Text: problemText(pullOutput + "\n" + err.Error()), ParseMode: telego.ModeHTML,
		})
		return editErr
	}
	if previousRevision == currentRevision {
		_, editErr := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(msg.Chat.ID), MessageID: status.MessageID,
			Text: "<b>No updates found!</b>", ParseMode: telego.ModeHTML,
		})
		return editErr
	}

	_, err = ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID: telegoutil.ID(msg.Chat.ID), MessageID: status.MessageID,
		Text: "<b>Update applied!</b>\n<i>Wait for the bot to compile and restart.</i>", ParseMode: telego.ModeHTML,
	})
	if err != nil {
		return err
	}
	deployOutput, err := runCommand(ctx, workdir, "bash", filepath.Join(workdir, "scripts/deploy.sh"))
	if err != nil {
		if isExpectedServiceRestart(deployOutput, err) {
			return nil
		}
		result := fmt.Sprintf("%s\n%s\n%s", pullOutput, deployOutput, err)
		_, editErr := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(msg.Chat.ID), MessageID: status.MessageID,
			Text: problemText(result), ParseMode: telego.ModeHTML,
		})
		return editErr
	}
	return nil
}
