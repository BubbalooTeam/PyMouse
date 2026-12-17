package eval

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"pymouse/pymouse/helpers/utils"
)

// Eval accepts a Go function body. It runs in a temporary Go program with
// ctx and bot (*telego.Bot) available, so snippets can use the bot API.
func Handler(ctx *telegohandler.Context, update telego.Update) error {
	msg := update.Message
	code := ""
	if msg.ReplyToMessage != nil {
		code = msg.ReplyToMessage.Text
		if code == "" {
			code = msg.ReplyToMessage.Caption
		}
	}
	if code == "" {
		code = strings.TrimSpace(utils.GetArgs(update))
	}
	if code == "" {
		_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
			ChatID: telegoutil.ID(msg.Chat.ID), Text: "<b>Use /eval followed by Go code or reply to a message containing code.</b>",
			ParseMode: telego.ModeHTML, ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return err
	}
	progress, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID: telegoutil.ID(msg.Chat.ID), Text: "<b>Evaluating code...</b>",
		ParseMode: telego.ModeHTML, ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	if err != nil {
		return err
	}
	program := "package main\nimport (\"context\"; \"fmt\"; \"os\"; \"github.com/mymmrac/telego\")\n" +
		"func main() { ctx := context.Background(); _ = ctx; options := []telego.BotOption{}; if api := os.Getenv(\"TELEGRAM_API_URL\"); api != \"\" { options = append(options, telego.WithAPIServer(api)) }; bot, err := telego.NewBot(os.Getenv(\"BOT_TOKEN\"), options...); if err != nil { panic(err) }; _ = fmt.Print; _ = bot\n" + code + "\n}\n"
	tmp, err := os.CreateTemp("", "pymouse-eval-*.go")
	if err != nil {
		return editResult(ctx, msg.Chat.ID, progress.MessageID, fmt.Sprintf("Execution failed: %v", err))
	}
	path := tmp.Name()
	defer os.Remove(path)
	if _, err := tmp.WriteString(program); err != nil {
		tmp.Close()
		return editResult(ctx, msg.Chat.ID, progress.MessageID, fmt.Sprintf("Execution failed: %v", err))
	}
	if err := tmp.Close(); err != nil {
		return editResult(ctx, msg.Chat.ID, progress.MessageID, fmt.Sprintf("Execution failed: %v", err))
	}
	workdir, err := os.Getwd()
	if err != nil {
		return editResult(ctx, msg.Chat.ID, progress.MessageID, fmt.Sprintf("Execution failed: %v", err))
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "go", "run", path)
	cmd.Dir = workdir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	result := strings.TrimSpace(stdout.String())
	if runErr != nil {
		if result != "" {
			result += "\n\n"
		}
		result += strings.TrimSpace(stderr.String())
		if result == "" {
			result = fmt.Sprintf("Execution failed: %v", runErr)
		}
	}
	if result == "" {
		result = "Execution completed with no output."
	}
	return editResult(ctx, msg.Chat.ID, progress.MessageID, result)
}
