package stickers

import (
	"fmt"
	"html"
	"os"
	"sync"
	"sync/atomic"

	"pymouse/pymouse/database/models"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/utils"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

func packKeyboard(l func(string) string, packID string) *telego.InlineKeyboardMarkup {
	return &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{{
		{Text: l("stickers.view-pack"), URL: packURL(packID)},
	}}}
}

// Steal copies the replied sticker or photo into one of the caller's packs:
// /steal | /kang [pack name] [emoji].
func Steal(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.errors.no-user"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	media, ok := extractReplyMedia(msg.ReplyToMessage)
	if !ok {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.steal.usage"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	userID := msg.From.ID
	title, emoji := parseStealArgs(utils.GetArgs(update))
	if index, err := strconv.Atoi(title); err == nil && index > 0 {
		if packs := validUserPacks(ctx, bot, userID); index <= len(packs) {
			title = packs[index-1].Title
		} else {
			bot.SendMessage(ctx, &telego.SendMessageParams{
				ChatID:    telegoutil.ID(msg.Chat.ID),
				Text:      fmt.Sprintf(l("stickers.switch.not-found"), html.EscapeString(title)),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: msg.MessageID,
				},
			})
			return nil
		}
	}
	if title == "" {
		if def := repositories.GetDefaultStickerPack(userID); def != nil {
			title = def.Title
		} else {
			packIndex := len(repositories.GetStickerPacks(userID)) + 1
			title = defaultPackTitle(msg.From.FirstName, packIndex)
		}
	}
	if emoji == "" {
		emoji = media.emoji
	}
	if emoji == "" {
		emoji = defaultEmoji
	}

	status, _ := bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            l("stickers.steal.working"),
		ParseMode:       "HTML",
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})

	botUser, err := bot.GetMe(ctx)
	if err != nil {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(msg.Chat.ID),
			MessageID: status.MessageID,
			Text:      l("stickers.errors.generic"),
			ParseMode: "HTML",
		})
		return nil
	}
	packID := buildPackID(userID, title, botUser.Username)
	if media.format == "video" {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(msg.Chat.ID),
			MessageID: status.MessageID,
			Text:      l("stickers.steal.converting"),
			ParseMode: "HTML",
		})
	}

	input, cleanup, err := buildInputSticker(ctx, bot, media, emoji)
	if err != nil {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(msg.Chat.ID),
			MessageID: status.MessageID,
			Text:      html.EscapeString(err.Error()),
			ParseMode: "HTML",
		})
		return nil
	}
	defer cleanup()

	_, err = addOrCreatePack(ctx, bot, userID, packID, title, input)
	if err != nil {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(msg.Chat.ID),
			MessageID: status.MessageID,
			Text:      mapStickerError(l, err),
			ParseMode: "HTML",
		})
		return nil
	}
	repositories.UpsertStickerPack(userID, packID, title)

	text := fmt.Sprintf(l("stickers.steal.success"), html.EscapeString(emoji))
	bot.EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      telegoutil.ID(msg.Chat.ID),
		MessageID:   status.MessageID,
		Text:        text,
		ParseMode:   "HTML",
		ReplyMarkup: packKeyboard(l, packID),
	})
	return nil
}

// StealPack copies every sticker from the replied-to sticker's set into one
// of the caller's packs: /stealpack | /kangpack [pack name] (default if omitted).
func StealPack(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.errors.no-user"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	repliedMsg := msg.ReplyToMessage
	if repliedMsg == nil || repliedMsg.Sticker == nil || repliedMsg.Sticker.SetName == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.stealpack.usage"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	userID := msg.From.ID
	title := normalizePackTitle(utils.GetArgs(update))
	var packs []models.StickerPack
	if title == "" {
		packs = validUserPacks(ctx, bot, userID)
		for _, pack := range packs {
			if pack.IsDefault {
				title = pack.Title
				break
			}
		}
		if title == "" {
			title = defaultPackTitle(msg.From.FirstName, len(packs)+1)
		}
	} else if index, parseErr := strconv.Atoi(title); parseErr == nil {
		packs = validUserPacks(ctx, bot, userID)
		if index < 1 || index > len(packs) {
			bot.SendMessage(ctx, &telego.SendMessageParams{
				ChatID:    telegoutil.ID(msg.Chat.ID),
				Text:      fmt.Sprintf(l("stickers.stealpack.not-found"), html.EscapeString(title)),
				ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{
					MessageID: msg.MessageID,
				},
			})
			return nil
		}
		title = packs[index-1].Title
	}

	status, _ := bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            l("stickers.stealpack.working"),
		ParseMode:       "HTML",
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})

	sourceSet, err := bot.GetStickerSet(ctx, &telego.GetStickerSetParams{Name: repliedMsg.Sticker.SetName})
	if err != nil {
		if isUnknownPackError(err) {
			bot.EditMessageText(ctx, &telego.EditMessageTextParams{
				ChatID:    telegoutil.ID(msg.Chat.ID),
				MessageID: status.MessageID,
				Text:      l("stickers.stealpack.source-gone"),
				ParseMode: "HTML",
			})
			return nil
		}
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(msg.Chat.ID),
			MessageID: status.MessageID,
			Text:      mapStickerError(l, err),
			ParseMode: "HTML",
		})
		return nil
	}

	botUser, err := bot.GetMe(ctx)
	if err != nil {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(msg.Chat.ID),
			MessageID: status.MessageID,
			Text:      l("stickers.errors.generic"),
			ParseMode: "HTML",
		})
		return nil
	}
	packID := buildPackID(userID, title, botUser.Username)
	existing, getErr := bot.GetStickerSet(ctx, &telego.GetStickerSetParams{Name: packID})
	if getErr == nil && len(sourceSet.Stickers) > 120-len(existing.Stickers) {
		token := uuid.NewString()[:8]
		var available []models.StickerPack
		for _, pack := range repositories.GetStickerPacks(userID) {
			if pack.PackID == packID {
				continue
			}
			set, err := bot.GetStickerSet(ctx, &telego.GetStickerSetParams{Name: pack.PackID})
			if err == nil && len(set.Stickers)+len(sourceSet.Stickers) <= 120 {
				available = append(available, pack)
			}
		}
		storeStealPackChoice(token, stealPackChoice{
			userID:      userID,
			chatID:      msg.Chat.ID,
			messageID:   status.MessageID,
			packID:      packID,
			title:       title,
			botUsername: botUser.Username,
			stickers:    sourceSet.Stickers,
			remaining:   120 - len(existing.Stickers),
			packs:       available,
		})
		keyboard := &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
			{{
				Text:         l("stickers.stealpack.split"),
				CallbackData: fmt.Sprintf("StickerPackChoice|%d|%s|split", userID, token),
			}},
			{{
				Text:         l("stickers.stealpack.new-pack"),
				CallbackData: fmt.Sprintf("StickerPackChoice|%d|%s|new", userID, token),
			}},
		}}
		if len(available) > 0 {
			keyboard.InlineKeyboard = append(keyboard.InlineKeyboard,
				[]telego.InlineKeyboardButton{{
					Text:         l("stickers.stealpack.use-existing"),
					CallbackData: fmt.Sprintf("StickerPackChoice|%d|%s|packs", userID, token),
				}},
			)
		}
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:      telegoutil.ID(msg.Chat.ID),
			MessageID:   status.MessageID,
			Text:        l("stickers.stealpack.capacity-choice"),
			ParseMode:   "HTML",
			ReplyMarkup: keyboard,
		})
		return nil
	}

	total := len(sourceSet.Stickers)
	var added, skipped int64
	var stoppedFull int64
	packReady := false

	if total > 0 {
		first := sourceSet.Stickers[0]
		emoji := first.Emoji
		if emoji == "" {
			emoji = defaultEmoji
		}
		input := telego.InputSticker{
			Sticker:   telego.InputFile{FileID: first.FileID},
			Format:    stickerFormat(first),
			EmojiList: []string{emoji},
		}
		_, opErr := addOrCreatePack(ctx, bot, userID, packID, title, input)
		switch {
		case opErr == nil:
			packReady = true
			atomic.AddInt64(&added, 1)
		case isPackFullError(opErr):
			atomic.StoreInt64(&stoppedFull, 1)
		default:
			bot.EditMessageText(ctx, &telego.EditMessageTextParams{
				ChatID:    telegoutil.ID(msg.Chat.ID),
				MessageID: status.MessageID,
				Text:      mapStickerError(l, opErr),
				ParseMode: "HTML",
			})
			return nil
		}
	}

	if atomic.LoadInt64(&stoppedFull) == 1 {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:      telegoutil.ID(msg.Chat.ID),
			MessageID:   status.MessageID,
			Text:        fmt.Sprintf(l("stickers.stealpack.full"), atomic.LoadInt64(&added)),
			ParseMode:   "HTML",
			ReplyMarkup: packKeyboard(l, packID),
		})
		return nil
	}

	if !packReady {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(msg.Chat.ID),
			MessageID: status.MessageID,
			Text:      l("stickers.stealpack.none-added"),
			ParseMode: "HTML",
		})
		return nil
	}

	// O restante é adicionado em paralelo com worker pool controlado.
	// Cada worker respeita o retry_after do Telegram (retryAfterFloodControl),
	// então não há risco de flood, só menor tempo ocioso entre requisições.
	if total > 1 {
		var wg sync.WaitGroup
		stickerChan := make(chan telego.Sticker, total-1)
		for _, s := range sourceSet.Stickers[1:] {
			stickerChan <- s
		}
		close(stickerChan)

		workers := 4
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for source := range stickerChan {
					if atomic.LoadInt64(&stoppedFull) == 1 {
						return
					}
					emoji := source.Emoji
					if emoji == "" {
						emoji = defaultEmoji
					}
					input := telego.InputSticker{
						Sticker:   telego.InputFile{FileID: source.FileID},
						Format:    stickerFormat(source),
						EmojiList: []string{emoji},
					}
					opErr := retryAfterFloodControl(ctx, func() error {
						return bot.AddStickerToSet(ctx, &telego.AddStickerToSetParams{
							UserID:  userID,
							Name:    packID,
							Sticker: input,
						})
					})
					if opErr != nil {
						if isPackFullError(opErr) {
							atomic.StoreInt64(&stoppedFull, 1)
							return
						}
						atomic.AddInt64(&skipped, 1)
						logrus.WithFields(logrus.Fields{
							"pack_id":        packID,
							"file_unique_id": source.FileUniqueID,
						}).WithError(opErr).Warn("Failed to copy sticker into pack")
						return
					}
					atomic.AddInt64(&added, 1)
				}
			}()
		}
		wg.Wait()
	}

	repositories.UpsertStickerPack(userID, packID, title)

	var text string
	switch {
	case atomic.LoadInt64(&stoppedFull) == 1:
		text = fmt.Sprintf(l("stickers.stealpack.full"), atomic.LoadInt64(&added))
	case atomic.LoadInt64(&skipped) > 0:
		text = fmt.Sprintf(l("stickers.stealpack.partial"), atomic.LoadInt64(&added), total, atomic.LoadInt64(&skipped))
	default:
		text = l("stickers.stealpack.done")
	}
	bot.EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      telegoutil.ID(msg.Chat.ID),
		MessageID:   status.MessageID,
		Text:        text,
		ParseMode:   "HTML",
		ReplyMarkup: packKeyboard(l, packID),
	})
	return nil
}

func stickerFormat(s telego.Sticker) string {
	switch {
	case s.IsAnimated:
		return "animated"
	case s.IsVideo:
		return "video"
	default:
		return "static"
	}
}

// GetSticker sends the replied sticker back as a plain file, with its emoji,
// file ID and source pack: /getsticker.
func GetSticker(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.ReplyToMessage == nil || msg.ReplyToMessage.Sticker == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.getsticker.usage"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	sticker := msg.ReplyToMessage.Sticker

	suffix, ok := stickerSuffix(sticker)
	if !ok {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.getsticker.animated-unsupported"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	filename := fmt.Sprintf("sticker-%s%s", sticker.FileUniqueID, suffix)
	path, err := downloadTelegramFile(ctx, bot, sticker.FileID, downloadDir(), filename)
	if err != nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.errors.fetch-failed"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	defer os.Remove(path)

	file, err := os.Open(path)
	if err != nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.errors.fetch-failed"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	defer file.Close()

	emoji := sticker.Emoji
	if emoji == "" {
		emoji = l("stickers.getsticker.no-emoji")
	}
	caption := fmt.Sprintf(l("stickers.getsticker.caption"), html.EscapeString(emoji), sticker.FileID)
	if sticker.SetName != "" {
		caption += fmt.Sprintf(l("stickers.getsticker.caption-pack"), html.EscapeString(sticker.SetName))
	}

	var markup *telego.InlineKeyboardMarkup
	if sticker.SetName != "" {
		markup = packKeyboard(l, sticker.SetName)
	}
	_, err = bot.SendDocument(ctx, &telego.SendDocumentParams{
		ChatID:                      telegoutil.ID(msg.Chat.ID),
		Document:                    telegoutil.File(file),
		Caption:                     caption,
		ParseMode:                   "HTML",
		ReplyMarkup:                 markup,
		DisableContentTypeDetection: true,
		ReplyParameters:             &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	return err
}

// DelSticker removes the replied sticker from one of the caller's own
// tracked packs: /delsticker.
func DelSticker(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.errors.no-user"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	if msg.ReplyToMessage == nil || msg.ReplyToMessage.Sticker == nil || msg.ReplyToMessage.Sticker.SetName == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.delsticker.usage"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	sticker := msg.ReplyToMessage.Sticker
	packs := validUserPacks(ctx, bot, msg.From.ID)
	var selected *models.StickerPack
	target := strings.TrimSpace(utils.GetArgs(update))
	if target != "" {
		selected = resolvePackTarget(packs, target)
		if selected == nil {
			bot.SendMessage(ctx, &telego.SendMessageParams{
				ChatID: telegoutil.ID(msg.Chat.ID), Text: fmt.Sprintf(l("stickers.delsticker.not-found"), html.EscapeString(target)), ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
			})
			return nil
		}
		if selected.PackID != sticker.SetName {
			bot.SendMessage(ctx, &telego.SendMessageParams{
				ChatID: telegoutil.ID(msg.Chat.ID), Text: l("stickers.delsticker.pack-mismatch"), ParseMode: "HTML",
				ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
			})
			return nil
		}
	} else {
		for i := range packs {
			if packs[i].PackID == sticker.SetName {
				selected = &packs[i]
				break
			}
		}
	}
	if selected == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.delsticker.not-tracked"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	if err := bot.DeleteStickerFromSet(ctx, &telego.DeleteStickerFromSetParams{Sticker: sticker.FileID}); err != nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.delsticker.failed"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            fmt.Sprintf(l("stickers.delsticker.done"), html.EscapeString(selected.Title)),
		ParseMode:       "HTML",
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	return nil
}

// MyPacks lists the sticker packs tracked for the caller, pruning any
// Telegram no longer recognizes: /mypacks.
func MyPacks(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.errors.no-user"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	packs := validUserPacks(ctx, bot, msg.From.ID)
	if len(packs) == 0 {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.mypacks.none"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	var lines []string
	lines = append(lines, fmt.Sprintf(l("stickers.mypacks.header"), html.EscapeString(msg.From.FirstName)))
	for i, p := range packs {
		line := fmt.Sprintf("%d. <a href=\"%s\">%s</a>", i+1, packURL(p.PackID), html.EscapeString(p.Title))
		if p.IsDefault {
			line += " ✓"
		}
		lines = append(lines, line)
	}
	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            strings.Join(lines, "\n"),
		ParseMode:       "HTML",
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	return nil
}

func copyStickerBatch(
	ctx *telegohandler.Context,
	bot *telego.Bot,
	userID int64,
	packID, title string,
	stickers []telego.Sticker,
) (int, int, error) {
	added, skipped := 0, 0
	for index, source := range stickers {
		emoji := source.Emoji
		if emoji == "" {
			emoji = defaultEmoji
		}
		input := telego.InputSticker{
			Sticker:   telego.InputFile{FileID: source.FileID},
			Format:    stickerFormat(source),
			EmojiList: []string{emoji},
		}
		var err error
		if added+skipped == 0 {
			_, err = addOrCreatePack(ctx, bot, userID, packID, title, input)
		} else {
			err = retryAfterFloodControl(ctx, func() error {
				return bot.AddStickerToSet(ctx, &telego.AddStickerToSetParams{
					UserID:  userID,
					Name:    packID,
					Sticker: input,
				})
			})
		}
		if err != nil {
			if isPackFullError(err) {
				return added, skipped, nil
			}
			if added+skipped == 0 {
				return 0, 0, err
			}
			skipped++
			logrus.WithFields(logrus.Fields{
				"pack_id":        packID,
				"sticker_index":  index + 1,
				"file_unique_id": source.FileUniqueID,
			}).WithError(err).Warn("Failed to copy sticker into pack")
		} else {
			added++
		}
	}
	return added, skipped, nil
}

// StealPackChoiceCallback applies the requested overflow strategy for /stealpack.
func StealPackChoiceCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	bot := ctx.Bot()
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	parts := strings.Split(cb.Data, "|")
	if len(parts) < 4 || len(parts) > 5 {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.not-found"),
			ShowAlert:       true,
		})
	}
	ownerID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || cb.From.ID != ownerID {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.not-for-you"),
			ShowAlert:       true,
		})
	}
	if chat.Type != telego.ChatTypePrivate {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.private-only"),
			ShowAlert:       true,
		})
	}
	if parts[0] == "StickerPackUse" && len(parts) == 4 {
		choice, found := getStealPackChoice(parts[2])
		if !found || choice.userID != cb.From.ID || choice.chatID != chat.ID {
			return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
				CallbackQueryID: cb.ID,
				Text:            l("stickers.stealpack.choice-expired"),
				ShowAlert:       true,
			})
		}
		index, err := strconv.Atoi(parts[3])
		if err != nil || index < 1 || index > len(choice.packs) {
			return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
				CallbackQueryID: cb.ID,
				Text:            l("stickers.switch.not-found"),
				ShowAlert:       true,
			})
		}
		choice, found = takeStealPackChoice(parts[2])
		if !found {
			return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
				CallbackQueryID: cb.ID,
				Text:            l("stickers.stealpack.choice-expired"),
				ShowAlert:       true,
			})
		}
		selected := choice.packs[index-1]
		set, err := bot.GetStickerSet(ctx, &telego.GetStickerSetParams{Name: selected.PackID})
		if err != nil || len(set.Stickers)+len(choice.stickers) > 120 {
			return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
				CallbackQueryID: cb.ID,
				Text:            l("stickers.stealpack.pack-no-longer-fits"),
				ShowAlert:       true,
			})
		}
		if err := bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "",
			ShowAlert:       false,
		}); err != nil {
			return err
		}
		added, skipped, err := copyStickerBatch(ctx, bot, choice.userID, selected.PackID, selected.Title, choice.stickers)
		if err != nil {
			return err
		}
		text := fmt.Sprintf(l("stickers.stealpack.existing-done"), added)
		if skipped > 0 {
			text = fmt.Sprintf(l("stickers.stealpack.partial"), added, len(choice.stickers), skipped)
		}
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:      telegoutil.ID(chat.ID),
			MessageID:   choice.messageID,
			Text:        text,
			ParseMode:   "HTML",
			ReplyMarkup: packKeyboard(l, selected.PackID),
		})
		return nil
	}
	if parts[3] == "packs" {
		choice, found := getStealPackChoice(parts[2])
		if !found || choice.userID != cb.From.ID || choice.chatID != chat.ID {
			return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
				CallbackQueryID: cb.ID,
				Text:            l("stickers.stealpack.choice-expired"),
				ShowAlert:       true,
			})
		}
		keyboard := &telego.InlineKeyboardMarkup{}
		for i, pack := range choice.packs {
			keyboard.InlineKeyboard = append(keyboard.InlineKeyboard,
				[]telego.InlineKeyboardButton{{
					Text:         fmt.Sprintf("%d. %s", i+1, pack.Title),
					CallbackData: fmt.Sprintf("StickerPackUse|%d|%s|%d", cb.From.ID, parts[2], i+1),
				}},
			)
		}
		if len(keyboard.InlineKeyboard) == 0 {
			return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
				CallbackQueryID: cb.ID,
				Text:            l("stickers.stealpack.choice-expired"),
				ShowAlert:       true,
			})
		}
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:      telegoutil.ID(chat.ID),
			MessageID:   cb.Message.GetMessageID(),
			Text:        l("stickers.stealpack.choose-pack"),
			ParseMode:   "HTML",
			ReplyMarkup: keyboard,
		})
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "",
			ShowAlert:       false,
		})
	}
	if len(parts) != 4 {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.not-found"),
			ShowAlert:       true,
		})
	}
	choice, found := takeStealPackChoice(parts[2])
	if !found || choice.userID != cb.From.ID || choice.chatID != chat.ID {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.stealpack.choice-expired"),
			ShowAlert:       true,
		})
	}
	if parts[3] != "split" && parts[3] != "new" {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.not-found"),
			ShowAlert:       true,
		})
	}
	if err := bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "",
		ShowAlert:       false,
	}); err != nil {
		return err
	}
	targetID, targetTitle := choice.packID, choice.title
	toCopy := choice.stickers
	if parts[3] == "split" {
		firstCount := choice.remaining
		if firstCount > len(toCopy) {
			firstCount = len(toCopy)
		}
		firstAdded, firstSkipped, err := copyStickerBatch(ctx, bot, choice.userID, targetID, targetTitle, toCopy[:firstCount])
		if err != nil {
			return err
		}
		secondTitle := normalizePackTitle(targetTitle + " (2)")
		secondID := buildPackID(choice.userID, secondTitle, choice.botUsername)
		secondAdded, secondSkipped, err := copyStickerBatch(ctx, bot, choice.userID, secondID, secondTitle, toCopy[firstCount:])
		if err != nil {
			return err
		}
		repositories.UpsertStickerPack(choice.userID, targetID, targetTitle)
		if secondAdded > 0 {
			repositories.UpsertStickerPack(choice.userID, secondID, secondTitle)
		}
		text := fmt.Sprintf(l("stickers.stealpack.split-done"), firstAdded, secondAdded, firstSkipped+secondSkipped)
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:      telegoutil.ID(chat.ID),
			MessageID:   choice.messageID,
			Text:        text,
			ParseMode:   "HTML",
			ReplyMarkup: packKeyboard(l, secondID),
		})
		return nil
	}
	title := normalizePackTitle(choice.title + " (2)")
	packID := buildPackID(choice.userID, title, choice.botUsername)
	added, skipped, err := copyStickerBatch(ctx, bot, choice.userID, packID, title, toCopy)
	if err != nil {
		return err
	}
	if added == 0 {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(chat.ID),
			MessageID: choice.messageID,
			Text:      l("stickers.stealpack.none-added"),
			ParseMode: "HTML",
		})
		return nil
	}
	repositories.UpsertStickerPack(choice.userID, packID, title)
	text := l("stickers.stealpack.done")
	if skipped > 0 {
		text = fmt.Sprintf(l("stickers.stealpack.partial"), added, len(toCopy), skipped)
	}
	bot.EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:      telegoutil.ID(chat.ID),
		MessageID:   choice.messageID,
		Text:        text,
		ParseMode:   "HTML",
		ReplyMarkup: packKeyboard(l, packID),
	})
	return nil
}

// Switch sets the caller's default pack by index or name: /switch [index|name].
func Switch(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.errors.no-user"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	target := strings.TrimSpace(utils.GetArgs(update))
	if target == "" {
		packs := validUserPacks(ctx, bot, msg.From.ID)
		if len(packs) == 0 {
			bot.SendMessage(ctx, &telego.SendMessageParams{
				ChatID:          telegoutil.ID(msg.Chat.ID),
				Text:            l("stickers.mypacks.none"),
				ParseMode:       "HTML",
				ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
			})
			return nil
		}
		keyboard := &telego.InlineKeyboardMarkup{}
		for i, pack := range packs {
			set, err := bot.GetStickerSet(ctx, &telego.GetStickerSetParams{Name: pack.PackID})
			if err == nil && len(set.Stickers) <= 120 {
				mark := "[ ]"
				if pack.IsDefault {
					mark = "[✔]"
				}
				keyboard.InlineKeyboard = append(keyboard.InlineKeyboard,
					[]telego.InlineKeyboardButton{{
						Text:         fmt.Sprintf("%s - %d. %s", mark, i+1, pack.Title),
						CallbackData: fmt.Sprintf("StickerSwitch|%d|%d", msg.From.ID, i+1),
					}},
				)
			}
		}
		if len(keyboard.InlineKeyboard) == 0 {
			bot.SendMessage(ctx, &telego.SendMessageParams{
				ChatID:          telegoutil.ID(msg.Chat.ID),
				Text:            l("stickers.switch.no-selectable"),
				ParseMode:       "HTML",
				ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
			})
			return nil
		}
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.switch.choose"),
			ParseMode:       "HTML",
			ReplyMarkup:     keyboard,
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	packs := validUserPacks(ctx, bot, msg.From.ID)
	if len(packs) == 0 {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.mypacks.none"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	selected := resolvePackTarget(packs, target)
	if selected == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("stickers.switch.not-found"), html.EscapeString(target)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	if selected.IsDefault {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("stickers.switch.already"), html.EscapeString(selected.Title)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	repositories.SetDefaultStickerPack(msg.From.ID, selected.PackID)
	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            fmt.Sprintf(l("stickers.switch.done"), html.EscapeString(selected.Title)),
		ParseMode:       "HTML",
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	return nil
}

// SwitchCallback changes the default pack from the /switch selection keyboard.
func SwitchCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	bot := ctx.Bot()
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)
	if cb.Message.GetChat().Type != telego.ChatTypePrivate {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.private-only"),
			ShowAlert:       true,
		})
	}
	var index int
	parts := strings.Split(cb.Data, "|")
	if len(parts) != 3 {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.not-found"),
			ShowAlert:       true,
		})
	}
	ownerID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || cb.From.ID != ownerID {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.not-for-you"),
			ShowAlert:       true,
		})
	}
	index, err = strconv.Atoi(parts[2])
	if err != nil {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.not-found"),
			ShowAlert:       true,
		})
	}
	packs := validUserPacks(ctx, bot, cb.From.ID)
	if index < 1 || index > len(packs) {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.not-found"),
			ShowAlert:       true,
		})
	}
	selected := packs[index-1]
	set, err := bot.GetStickerSet(ctx, &telego.GetStickerSetParams{Name: selected.PackID})
	if err != nil || len(set.Stickers) > 120 {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            l("stickers.switch.too-large"),
			ShowAlert:       true,
		})
	}
	if selected.IsDefault {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            fmt.Sprintf(l("stickers.switch.already"), html.EscapeString(selected.Title)),
			ShowAlert:       false,
		})
	}
	repositories.SetDefaultStickerPack(cb.From.ID, selected.PackID)
	bot.EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:    telegoutil.ID(chat.ID),
		MessageID: cb.Message.GetMessageID(),
		Text:      fmt.Sprintf(l("stickers.switch.done"), html.EscapeString(selected.Title)),
		ParseMode: "HTML",
	})
	return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "",
		ShowAlert:       false,
	})
}

// DelPack deletes one of the caller's tracked sticker sets entirely (via the
// Bot API, since the bot created it) and stops tracking it: /delpack [index|name].
func DelPack(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.errors.no-user"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	target := strings.TrimSpace(utils.GetArgs(update))
	if target == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.delpack.usage"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	packs := validUserPacks(ctx, bot, msg.From.ID)
	if len(packs) == 0 {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.mypacks.none"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	selected := resolvePackTarget(packs, target)
	if selected == nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("stickers.delpack.not-found"), html.EscapeString(target)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	if err := bot.DeleteStickerSet(ctx, &telego.DeleteStickerSetParams{Name: selected.PackID}); err != nil {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("stickers.delpack.failed"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	repositories.RemoveStickerPack(msg.From.ID, selected.PackID)
	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:    telegoutil.ID(msg.Chat.ID),
		Text:      fmt.Sprintf(l("stickers.delpack.done"), html.EscapeString(selected.Title)),
		ParseMode: "HTML",
		ReplyParameters: &telego.ReplyParameters{
			MessageID: msg.MessageID,
		},
	})
	return nil
}
