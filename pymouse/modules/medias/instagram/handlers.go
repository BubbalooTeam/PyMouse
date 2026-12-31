package instagram

import (
	"context"
	"fmt"
	"os"
	"strings"

	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/helpers/utils"
	"pymouse/pymouse/modules/medialib"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

const mediaGroupLimit = 10

// InstagramDLHandler handles /instagram commands and auto-download of
// Instagram links sent in chat.
func InstagramDLHandler(ctx *telegohandler.Context, update telego.Update) error {
	if update.Message == nil {
		return nil
	}
	query := strings.TrimSpace(utils.GetArgs(update))
	if query == "" {
		query = strings.TrimRight(strings.TrimSpace(update.Message.Text), ".,!?)]}")
	}
	bot := ctx.Bot()
	messageText := strings.TrimSpace(update.Message.Text)
	autoDownload := !strings.HasPrefix(messageText, "/") && !strings.HasPrefix(messageText, "!")
	l := i18n.Locale(update.Message.Chat)
	if query == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(update.Message.Chat.ID),
			Text:            l("instagram-dl.checkers.no-args"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: update.Message.MessageID},
		})
		return nil
	}
	if !strings.Contains(query, "instagram.com/") {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(update.Message.Chat.ID),
			Text:            l("instagram-dl.checkers.invalid-url"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: update.Message.MessageID},
		})
		return nil
	}

	download, err := DownloadPost(context.Background(), query)
	if err != nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(update.Message.Chat.ID),
			Text:            l("instagram-dl.checkers.download-failed"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: update.Message.MessageID},
		})
		return err
	}
	defer os.RemoveAll(download.Directory)
	openButton := &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{{{
		Text: fmt.Sprintf(l("buttons.open-in"), "Instagram"), URL: download.SourceURL,
	}}}}

	for start := 0; start < len(download.Files); {
		end := start + mediaGroupLimit
		if end > len(download.Files) {
			end = len(download.Files)
		}
		batch := download.Files[start:end]
		if len(batch) == 1 {
			file, openErr := os.Open(batch[0].Path)
			if openErr != nil {
				return openErr
			}
			caption := ""
			if start == 0 {
				caption = download.Caption
			}
			if batch[0].Kind == medialib.MediaPhoto {
				_, err = bot.SendPhoto(ctx, &telego.SendPhotoParams{
					ChatID:          telegoutil.ID(update.Message.Chat.ID),
					Photo:           telego.InputFile{File: file},
					Caption:         caption,
					ParseMode:       "HTML",
					ReplyMarkup:     openButton,
					ReplyParameters: &telego.ReplyParameters{MessageID: update.Message.MessageID},
				})
			} else {
				_, err = bot.SendVideo(ctx, &telego.SendVideoParams{
					ChatID:          telegoutil.ID(update.Message.Chat.ID),
					Video:           telego.InputFile{File: file},
					Caption:         caption,
					ParseMode:       "HTML",
					ReplyMarkup:     openButton,
					ReplyParameters: &telego.ReplyParameters{MessageID: update.Message.MessageID},
				})
			}
			_ = file.Close()
			if err != nil {
				if autoDownload && telegram.IsChatSendPermissionError(err) {
					disableAutoDownload(update.Message.Chat.ID)
				}
				return err
			}
			start = end
			continue
		}

		media := make([]telego.InputMedia, 0, len(batch))
		for i, item := range batch {
			caption := ""
			if start == 0 && i == 0 {
				caption = download.Caption
			}
			input, openErr := item.ToInputMedia(caption)
			if openErr != nil {
				for _, entry := range media {
					closeMediaFile(entry)
				}
				return openErr
			}
			media = append(media, input)
		}
		reply := (*telego.ReplyParameters)(nil)
		if start == 0 {
			reply = &telego.ReplyParameters{MessageID: update.Message.MessageID}
		}
		sent, sendErr := bot.SendMediaGroup(ctx, &telego.SendMediaGroupParams{
			ChatID:          telegoutil.ID(update.Message.Chat.ID),
			Media:           media,
			ReplyParameters: reply,
		})
		for _, entry := range media {
			closeMediaFile(entry)
		}
		if sendErr != nil {
			if autoDownload && telegram.IsChatSendPermissionError(sendErr) {
				disableAutoDownload(update.Message.Chat.ID)
			}
			return sendErr
		}
		if start == 0 && len(sent) > 0 {
			_, _ = bot.EditMessageReplyMarkup(ctx, &telego.EditMessageReplyMarkupParams{
				ChatID: telegoutil.ID(update.Message.Chat.ID), MessageID: sent[0].MessageID, ReplyMarkup: openButton,
			})
		}
		start = end
	}
	return nil
}

func disableAutoDownload(chatID int64) {
	repositories.SetAutoMediaProviderEnabled(chatID, "instagram", false)
}

func closeMediaFile(media telego.InputMedia) {
	switch item := media.(type) {
	case *telego.InputMediaPhoto:
		if file, ok := item.Media.File.(*os.File); ok {
			_ = file.Close()
		}
	case *telego.InputMediaVideo:
		if file, ok := item.Media.File.(*os.File); ok {
			_ = file.Close()
		}
	}
}
