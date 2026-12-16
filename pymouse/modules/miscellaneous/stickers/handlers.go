package stickers

import (
	"fmt"
	"html"
	"os"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/utils"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

// reply sends a plain HTML-formatted reply to msg. Every handler in this
// module answers directly like this: no inline keyboards, no special
// messages, matching the rest of PyMouse's simple command style.
func reply(ctx *telegohandler.Context, msg *telego.Message, text string) error {
	_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID:    telegoutil.ID(msg.Chat.ID),
		Text:      text,
		ParseMode: "HTML",
		ReplyParameters: &telego.ReplyParameters{
			MessageID: msg.MessageID,
		},
	})
	return err
}

func editText(ctx *telegohandler.Context, chatID int64, messageID int, text string) {
	ctx.Bot().EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:    telegoutil.ID(chatID),
		MessageID: messageID,
		Text:      text,
		ParseMode: "HTML",
	})
}

// Steal copies the replied sticker or photo into one of the caller's packs:
// /steal | /kang [pack name] [emoji].
func Steal(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		return reply(ctx, msg, l("stickers.errors.no-user"))
	}

	media, ok := extractReplyMedia(msg.ReplyToMessage)
	if !ok {
		return reply(ctx, msg, l("stickers.steal.usage"))
	}

	userID := msg.From.ID
	title, emoji := parseStealArgs(utils.GetArgs(update))
	if title == "" {
		if def := repositories.GetDefaultStickerPack(userID); def != nil {
			title = def.Title
		} else {
			title = defaultPackTitle(l, msg.From.FirstName)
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
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})

	botUser, err := bot.GetMe(ctx)
	if err != nil {
		editText(ctx, msg.Chat.ID, status.MessageID, l("stickers.errors.generic"))
		return nil
	}
	packID := buildPackID(userID, title, botUser.Username)

	input, cleanup, err := buildInputSticker(ctx, bot, media, emoji)
	if err != nil {
		editText(ctx, msg.Chat.ID, status.MessageID, err.Error())
		return nil
	}
	defer cleanup()

	created, err := addOrCreatePack(ctx, bot, userID, packID, title, input)
	if err != nil {
		editText(ctx, msg.Chat.ID, status.MessageID, mapStickerError(l, err))
		return nil
	}
	repositories.UpsertStickerPack(userID, packID, title)

	key := "stickers.steal.saved"
	if created {
		key = "stickers.steal.created"
	}
	editText(ctx, msg.Chat.ID, status.MessageID, fmt.Sprintf(l(key), packURL(packID), html.EscapeString(title)))
	return nil
}

// StealPack copies every sticker from the replied-to sticker's set into one
// of the caller's packs: /stealpack | /kangpack [pack name].
func StealPack(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		return reply(ctx, msg, l("stickers.errors.no-user"))
	}

	repliedMsg := msg.ReplyToMessage
	if repliedMsg == nil || repliedMsg.Sticker == nil || repliedMsg.Sticker.SetName == "" {
		return replyStealPackUsage(ctx, msg, l)
	}

	title := normalizePackTitle(utils.GetArgs(update))
	if title == "" {
		return replyStealPackUsage(ctx, msg, l)
	}

	userID := msg.From.ID
	status, _ := bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            l("stickers.stealpack.working"),
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})

	sourceSet, err := bot.GetStickerSet(ctx, &telego.GetStickerSetParams{Name: repliedMsg.Sticker.SetName})
	if err != nil {
		if isUnknownPackError(err) {
			editText(ctx, msg.Chat.ID, status.MessageID, l("stickers.stealpack.source-gone"))
			return nil
		}
		editText(ctx, msg.Chat.ID, status.MessageID, mapStickerError(l, err))
		return nil
	}

	botUser, err := bot.GetMe(ctx)
	if err != nil {
		editText(ctx, msg.Chat.ID, status.MessageID, l("stickers.errors.generic"))
		return nil
	}
	packID := buildPackID(userID, title, botUser.Username)

	total := len(sourceSet.Stickers)
	added, skipped := 0, 0
	packReady := false
	stoppedFull := false

	for i, source := range sourceSet.Stickers {
		emoji := source.Emoji
		if emoji == "" {
			emoji = defaultEmoji
		}
		input := telego.InputSticker{
			Sticker:   telego.InputFile{FileID: source.FileID},
			Format:    stickerFormat(source),
			EmojiList: []string{emoji},
		}

		var opErr error
		if !packReady {
			_, opErr = addOrCreatePack(ctx, bot, userID, packID, title, input)
			packReady = opErr == nil
		} else {
			opErr = retryAfterFloodControl(ctx, func() error {
				return bot.AddStickerToSet(ctx, &telego.AddStickerToSetParams{UserID: userID, Name: packID, Sticker: input})
			})
		}

		switch {
		case opErr == nil:
			added++
		case isPackFullError(opErr):
			stoppedFull = true
		case !packReady:
			editText(ctx, msg.Chat.ID, status.MessageID, mapStickerError(l, opErr))
			return nil
		default:
			skipped++
		}
		if stoppedFull {
			break
		}

		if (i+1)%10 == 0 || i+1 == total {
			editText(ctx, msg.Chat.ID, status.MessageID, fmt.Sprintf(l("stickers.stealpack.progress"), i+1, total))
		}
	}

	if !packReady {
		editText(ctx, msg.Chat.ID, status.MessageID, l("stickers.stealpack.none-added"))
		return nil
	}
	repositories.UpsertStickerPack(userID, packID, title)

	escapedTitle, url := html.EscapeString(title), packURL(packID)
	switch {
	case stoppedFull:
		editText(ctx, msg.Chat.ID, status.MessageID, fmt.Sprintf(l("stickers.stealpack.full"), added, url, escapedTitle))
	case skipped > 0:
		editText(ctx, msg.Chat.ID, status.MessageID, fmt.Sprintf(l("stickers.stealpack.partial"), added, total, skipped, url, escapedTitle))
	default:
		editText(ctx, msg.Chat.ID, status.MessageID, fmt.Sprintf(l("stickers.stealpack.done"), url, escapedTitle))
	}
	return nil
}

func replyStealPackUsage(ctx *telegohandler.Context, msg *telego.Message, l func(string) string) error {
	return reply(ctx, msg, l("stickers.stealpack.usage"))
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
		return reply(ctx, msg, l("stickers.getsticker.usage"))
	}
	sticker := msg.ReplyToMessage.Sticker

	suffix, ok := stickerSuffix(sticker)
	if !ok {
		return reply(ctx, msg, l("stickers.getsticker.animated-unsupported"))
	}

	filename := fmt.Sprintf("sticker-%s%s", sticker.FileUniqueID, suffix)
	path, err := downloadTelegramFile(ctx, bot, sticker.FileID, downloadDir(), filename)
	if err != nil {
		return reply(ctx, msg, l("stickers.errors.fetch-failed"))
	}
	defer os.Remove(path)

	file, err := os.Open(path)
	if err != nil {
		return reply(ctx, msg, l("stickers.errors.fetch-failed"))
	}
	defer file.Close()

	emoji := sticker.Emoji
	if emoji == "" {
		emoji = l("stickers.getsticker.no-emoji")
	}
	caption := fmt.Sprintf(l("stickers.getsticker.caption"), emoji, sticker.FileID)
	if sticker.SetName != "" {
		caption += fmt.Sprintf(l("stickers.getsticker.caption-pack"), packURL(sticker.SetName), html.EscapeString(sticker.SetName))
	}

	_, err = bot.SendDocument(ctx, &telego.SendDocumentParams{
		ChatID:                      telegoutil.ID(msg.Chat.ID),
		Document:                    telegoutil.File(file),
		Caption:                     caption,
		ParseMode:                   "HTML",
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
		return reply(ctx, msg, l("stickers.errors.no-user"))
	}
	if msg.ReplyToMessage == nil || msg.ReplyToMessage.Sticker == nil || msg.ReplyToMessage.Sticker.SetName == "" {
		return reply(ctx, msg, l("stickers.delsticker.usage"))
	}
	sticker := msg.ReplyToMessage.Sticker

	packs := repositories.GetStickerPacks(msg.From.ID)
	var owned *string
	for _, p := range packs {
		if p.PackID == sticker.SetName {
			title := p.Title
			owned = &title
			break
		}
	}
	if owned == nil {
		return reply(ctx, msg, l("stickers.delsticker.not-tracked"))
	}

	if err := bot.DeleteStickerFromSet(ctx, &telego.DeleteStickerFromSetParams{Sticker: sticker.FileID}); err != nil {
		return reply(ctx, msg, l("stickers.delsticker.failed"))
	}
	return reply(ctx, msg, fmt.Sprintf(l("stickers.delsticker.done"), html.EscapeString(*owned)))
}

// MyPacks lists the sticker packs tracked for the caller, pruning any
// Telegram no longer recognizes: /mypacks.
func MyPacks(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		return reply(ctx, msg, l("stickers.errors.no-user"))
	}

	packs := validUserPacks(ctx, bot, msg.From.ID)
	if len(packs) == 0 {
		return reply(ctx, msg, l("stickers.mypacks.none"))
	}

	var lines []string
	lines = append(lines, fmt.Sprintf(l("stickers.mypacks.header"), html.EscapeString(msg.From.FirstName)))
	for i, p := range packs {
		line := fmt.Sprintf(l("stickers.mypacks.row"), i+1, packURL(p.PackID), html.EscapeString(p.Title))
		if p.IsDefault {
			line += " " + l("stickers.mypacks.default-mark")
		}
		lines = append(lines, line)
	}
	return reply(ctx, msg, strings.Join(lines, "\n"))
}

// Switch sets the caller's default pack by index or name: /switch [index|name].
func Switch(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		return reply(ctx, msg, l("stickers.errors.no-user"))
	}
	target := strings.TrimSpace(utils.GetArgs(update))
	if target == "" {
		return reply(ctx, msg, l("stickers.switch.usage"))
	}

	packs := validUserPacks(ctx, bot, msg.From.ID)
	if len(packs) == 0 {
		return reply(ctx, msg, l("stickers.mypacks.none"))
	}
	selected := resolvePackTarget(packs, target)
	if selected == nil {
		return reply(ctx, msg, fmt.Sprintf(l("stickers.switch.not-found"), html.EscapeString(target)))
	}
	if selected.IsDefault {
		return reply(ctx, msg, fmt.Sprintf(l("stickers.switch.already"), html.EscapeString(selected.Title)))
	}

	repositories.SetDefaultStickerPack(msg.From.ID, selected.PackID)
	return reply(ctx, msg, fmt.Sprintf(l("stickers.switch.done"), html.EscapeString(selected.Title)))
}

// DelPack deletes one of the caller's tracked sticker sets entirely (via the
// Bot API, since the bot created it) and stops tracking it: /delpack [index|name].
func DelPack(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	if msg.From == nil {
		return reply(ctx, msg, l("stickers.errors.no-user"))
	}
	target := strings.TrimSpace(utils.GetArgs(update))
	if target == "" {
		return reply(ctx, msg, l("stickers.delpack.usage"))
	}

	packs := validUserPacks(ctx, bot, msg.From.ID)
	if len(packs) == 0 {
		return reply(ctx, msg, l("stickers.mypacks.none"))
	}
	selected := resolvePackTarget(packs, target)
	if selected == nil {
		return reply(ctx, msg, fmt.Sprintf(l("stickers.delpack.not-found"), html.EscapeString(target)))
	}

	if err := bot.DeleteStickerSet(ctx, &telego.DeleteStickerSetParams{Name: selected.PackID}); err != nil {
		return reply(ctx, msg, l("stickers.delpack.failed"))
	}
	repositories.RemoveStickerPack(msg.From.ID, selected.PackID)
	return reply(ctx, msg, fmt.Sprintf(l("stickers.delpack.done"), html.EscapeString(selected.Title)))
}
