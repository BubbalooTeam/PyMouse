package broadcast

import (
	"context"
	"fmt"
	"strings"
	"time"

	"pymouse/pymouse/database/repositories"

	"github.com/google/uuid"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

func Handler(ctx *telegohandler.Context, update telego.Update) error {
	msg := update.Message
	body, entities := payload(update)
	if strings.TrimSpace(body) == "" {
		_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
			ChatID: telegoutil.ID(msg.Chat.ID), Text: "<b>Provide text or reply to the message you want to broadcast.</b>",
			ParseMode: telego.ModeHTML, ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return err
	}

	token := uuid.NewString()
	ownerID := int64(0)
	if msg.From != nil {
		ownerID = msg.From.ID
	}
	jobs.Store(token, &job{ownerID: ownerID, body: body, entities: entities})
	time.AfterFunc(10*time.Minute, func() {
		value, ok := jobs.Load(token)
		if !ok {
			return
		}
		current := value.(*job)
		current.mu.Lock()
		if !current.started {
			current.done = true
			jobs.Delete(token)
		}
		current.mu.Unlock()
	})

	_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID: telegoutil.ID(msg.Chat.ID), Text: "<b>Choose the audience for this broadcast:</b>", ParseMode: telego.ModeHTML,
		ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
			{{Text: "Groups", CallbackData: "sudo-bc|groups|" + token}, {Text: "Users", CallbackData: "sudo-bc|users|" + token}},
			{{Text: "General announcement", CallbackData: "sudo-bc|all|" + token}},
			{{Text: "Cancel", CallbackData: "sudo-bc|cancel|" + token}},
		}},
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	if err != nil {
		jobs.Delete(token)
	}
	return err
}

func Callback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	parts := strings.SplitN(cb.Data, "|", 3)
	if len(parts) != 3 || (parts[1] != "groups" && parts[1] != "users" && parts[1] != "all" && parts[1] != "cancel") {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: "Invalid broadcast."})
	}
	value, ok := jobs.Load(parts[2])
	if !ok {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: "This broadcast has expired."})
	}
	current := value.(*job)
	if cb.From.ID != current.ownerID {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: "Only the developer who started this broadcast can use these buttons."})
	}
	callbackMessage, ok := cb.Message.(*telego.Message)
	if !ok {
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: "Could not edit this broadcast message."})
	}

	current.mu.Lock()
	if parts[1] == "cancel" {
		if current.done {
			current.mu.Unlock()
			return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: "This broadcast has already finished."})
		}
		if !current.started {
			current.done = true
			jobs.Delete(parts[2])
		}
		cancel := current.cancel
		current.mu.Unlock()
		if cancel != nil {
			cancel()
			_, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
				ChatID: telegoutil.ID(callbackMessage.Chat.ID), MessageID: callbackMessage.MessageID,
				Text: "<b>Cancellation requested...</b>", ParseMode: telego.ModeHTML,
				ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{}},
			})
			return err
		}
		_, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(callbackMessage.Chat.ID), MessageID: callbackMessage.MessageID,
			Text: "<b>Broadcast canceled.</b>", ParseMode: telego.ModeHTML,
			ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{}},
		})
		return err
	}
	if current.started || current.done {
		current.mu.Unlock()
		return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: "This broadcast has already started or finished."})
	}
	current.started = true
	editCtx := ctx.WithoutCancel()
	jobCtx, cancel := context.WithCancel(editCtx)
	current.cancel = cancel
	body := current.body
	entities := append([]telego.MessageEntity(nil), current.entities...)
	current.mu.Unlock()

	var groups, users []int64
	if parts[1] == "groups" || parts[1] == "all" {
		for _, chat := range repositories.GetAllChats() {
			groups = append(groups, chat.ChatID)
		}
	}
	if parts[1] == "users" || parts[1] == "all" {
		for _, user := range repositories.GetAllUsers() {
			users = append(users, user.UserID)
		}
	}
	_, err := ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID: telegoutil.ID(callbackMessage.Chat.ID), MessageID: callbackMessage.MessageID,
		Text: "<b>Broadcasting…</b>", ParseMode: telego.ModeHTML,
		ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{{
			{Text: "Cancel broadcast", CallbackData: "sudo-bc|cancel|" + parts[2]},
		}}},
	})
	if err != nil {
		cancel()
		current.mu.Lock()
		current.done = true
		current.cancel = nil
		current.mu.Unlock()
		jobs.Delete(parts[2])
		_ = ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: "Could not start this broadcast."})
		return err
	}
	if err := ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID}); err != nil {
		logrus.WithError(err).Warn("Failed to answer broadcast callback")
	}
	bot := ctx.Bot()
	chatID, messageID := callbackMessage.Chat.ID, callbackMessage.MessageID
	go runBroadcast(jobCtx, cancel, editCtx, bot, current, parts[2], chatID, messageID, users, groups, body, entities)
	return nil
}

func runBroadcast(
	jobCtx context.Context,
	cancel context.CancelFunc,
	ctx *telegohandler.Context,
	bot *telego.Bot,
	current *job,
	token string,
	chatID int64,
	messageID int,
	users, groups []int64,
	body string,
	entities []telego.MessageEntity,
) {
	started := time.Now()
	defer func() {
		cancel()
		current.mu.Lock()
		current.done = true
		current.cancel = nil
		current.mu.Unlock()
		jobs.Delete(token)
	}()
	var usersSent, usersFailed, groupsSent, groupsFailed int
	progress := time.NewTicker(5 * time.Minute)
	defer progress.Stop()
	updateProgress := func() {
		_, err := bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telegoutil.ID(chatID), MessageID: messageID,
			Text:      fmt.Sprintf("<b>Broadcasting…</b>\n<b>Users:</b> %d/%d\n<b>Groups:</b> %d/%d", usersSent+usersFailed, len(users), groupsSent+groupsFailed, len(groups)),
			ParseMode: telego.ModeHTML,
			ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{{
				{Text: "Cancel broadcast", CallbackData: "sudo-bc|cancel|" + token},
			}}},
		})
		if err != nil {
			logrus.WithError(err).Warn("Failed to update broadcast progress")
		}
	}
	sendToTargets := func(targets []int64, sent, failed *int) {
		for _, target := range targets {
			if jobCtx.Err() != nil {
				break
			}
			sendCtx, sendCancel := context.WithTimeout(jobCtx, 30*time.Second)
			result := make(chan error, 1)
			go func() {
				_, err := bot.SendMessage(sendCtx, &telego.SendMessageParams{
					ChatID: telegoutil.ID(target), Text: body, Entities: entities,
				})
				result <- err
			}()
			var sendErr error
			waiting := true
			for waiting {
				select {
				case sendErr = <-result:
					waiting = false
				case <-progress.C:
					updateProgress()
				case <-jobCtx.Done():
					sendCancel()
					return
				}
			}
			sendCancel()
			if sendErr != nil {
				*failed++
			} else {
				*sent++
			}
			throttle := time.NewTimer(40 * time.Millisecond)
			waiting = true
			for waiting {
				select {
				case <-throttle.C:
					waiting = false
				case <-jobCtx.Done():
					if !throttle.Stop() {
						select {
						case <-throttle.C:
						default:
						}
					}
					return
				case <-progress.C:
					updateProgress()
				}
			}
		}
	}
	sendToTargets(users, &usersSent, &usersFailed)
	sendToTargets(groups, &groupsSent, &groupsFailed)
	totalSent := usersSent + groupsSent
	status := "Completed"
	if jobCtx.Err() != nil {
		status = "Canceled"
	}
	_, err := bot.EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID: telegoutil.ID(chatID), MessageID: messageID,
		Text: fmt.Sprintf(
			"<b>%s</b>\n<b>Users:</b> %d/%d\n<b>Groups:</b> %d/%d\n<b>Total successful sends:</b> %d\n<b>Users failed:</b> %d/%d\n<b>Groups failed:</b> %d/%d\n<b>Total time:</b> %s",
			status, usersSent, len(users), groupsSent, len(groups), totalSent,
			usersFailed, len(users), groupsFailed, len(groups), time.Since(started).Round(time.Millisecond),
		),
		ParseMode: telego.ModeHTML, ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{}},
	})
	if err != nil {
		logrus.WithError(err).Error("Failed to finalize broadcast")
	}
}
