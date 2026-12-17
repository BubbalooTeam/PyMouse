package eval

import (
	"html"
	"os"
	"unicode/utf16"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

func editResult(ctx *telegohandler.Context, chatID int64, messageID int, text string) error {
	if len(utf16.Encode([]rune(text))) <= 4096 {
		_, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(chatID), MessageID: messageID,
			Text: "<pre>" + html.EscapeString(text) + "</pre>", ParseMode: telego.ModeHTML,
		})
		return err
	}

	file, err := os.CreateTemp("", "pymouse-eval-*.txt")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.WriteString(text); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Seek(0, 0); err != nil {
		file.Close()
		return err
	}
	_, sendErr := ctx.Bot().SendDocument(ctx, &telego.SendDocumentParams{
		ChatID: telegoutil.ID(chatID), Document: telego.InputFile{File: file},
		ReplyParameters: &telego.ReplyParameters{MessageID: messageID},
	})
	closeErr := file.Close()
	if sendErr != nil {
		return sendErr
	}
	if closeErr != nil {
		return closeErr
	}
	_, err = ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID: telegoutil.ID(chatID), MessageID: messageID,
		Text: "<b>Evaluation completed. The output was sent as a document.</b>", ParseMode: telego.ModeHTML,
	})
	return err
}
