package web

import (
	"fmt"
	"html"
	"strings"

	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/utils"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

var ipFieldsOrder = []string{"ip", "hostname", "city", "region", "country", "loc", "org", "postal", "timezone"}

// IPInfo é o handler dos comandos /ip e /ipinfo. Consulta informações de um
// IP ou domínio. Quando vários IPs são informados, exibe um teclado inline
// para escolher qual deles inspecionar.
func IPInfo(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	args := strings.TrimSpace(utils.GetArgs(update))
	if args == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("web.ip.usage"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	ips := getIPsFromString(args)
	if len(ips) == 0 {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("web.ip.invalid"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	if len(ips) == 1 {
		return sendIPInfo(ctx, bot, msg, l, ips[0])
	}

	keyboard := &telego.InlineKeyboardMarkup{}
	for _, ip := range ips {
		keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, []telego.InlineKeyboardButton{{
			Text:         ip,
			CallbackData: "web_ip:" + encodeIP(ip),
		}})
	}
	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            l("web.ip.select"),
		ParseMode:       "HTML",
		ReplyMarkup:     keyboard,
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	return nil
}

// IPInfoCallback trata a seleção de um IP pelo teclado inline de /ip.
func IPInfoCallback(ctx *telegohandler.Context, update telego.Update) error {
	cb := update.CallbackQuery
	bot := ctx.Bot()
	chat := cb.Message.GetChat()
	l := i18n.Locale(chat)

	data := cb.Data
	if !strings.HasPrefix(data, "web_ip:") {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
		})
	}
	ip, err := decodeIP(strings.TrimPrefix(data, "web_ip:"))
	if err != nil {
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
		})
	}

	info, err := fetchIPInfo(ip)
	if err != nil || len(info) == 0 {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(chat.ID),
			MessageID: cb.Message.GetMessageID(),
			Text:      fmt.Sprintf(l("web.ip.no-info"), html.EscapeString(ip)),
			ParseMode: "HTML",
		})
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
	}
	if _, bogon := info["bogon"]; bogon {
		bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID:    telegoutil.ID(chat.ID),
			MessageID: cb.Message.GetMessageID(),
			Text:      fmt.Sprintf(l("web.ip.bogon"), html.EscapeString(ip)),
			ParseMode: "HTML",
		})
		return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
	}
	bot.EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:    telegoutil.ID(chat.ID),
		MessageID: cb.Message.GetMessageID(),
		Text:      formatIPInfo(l, ip, info),
		ParseMode: "HTML",
	})
	return bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
}

// sendIPInfo consulta e envia as informações de um único IP.
func sendIPInfo(ctx *telegohandler.Context, bot *telego.Bot, msg *telego.Message, l func(string) string, ip string) error {
	info, err := fetchIPInfo(ip)
	if err != nil || len(info) == 0 {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("web.ip.no-info"), html.EscapeString(ip)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	if _, bogon := info["bogon"]; bogon {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("web.ip.bogon"), html.EscapeString(ip)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            formatIPInfo(l, ip, info),
		ParseMode:       "HTML",
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	return nil
}

// formatIPInfo monta o texto formatado com as informações de um IP.
func formatIPInfo(l func(string) string, ip string, info map[string]any) string {
	lines := []string{fmt.Sprintf("<b>%s</b>", l("web.ip.title"))}
	emitted := map[string]bool{}
	for _, key := range ipFieldsOrder {
		value, ok := info[key]
		if !ok || value == nil {
			continue
		}
		strValue, _ := value.(string)
		if strValue == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("<b>%s</b>: <code>%s</code>",
			html.EscapeString(l("web.ip.fields."+key)), html.EscapeString(strValue)))
		emitted[key] = true
	}
	if !emitted["ip"] {
		lines = append(lines, fmt.Sprintf("<b>%s</b>: <code>%s</code>",
			html.EscapeString(l("web.ip.fields.ip")), html.EscapeString(ip)))
	}
	return strings.Join(lines, "\n")
}

// URLNormalize é o handler do comando /url. Normaliza uma URL e mostra a
// entrada e o resultado.
func URLNormalize(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	raw := strings.TrimSpace(utils.GetArgs(update))
	if raw == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("web.url.usage"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	normalized := normalizeURL(raw)
	if normalized == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("web.url.invalid"), html.EscapeString(raw)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}
	if normalized == raw {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("web.url.already-normalized"), html.EscapeString(raw)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	text := fmt.Sprintf(
		"<b>%s</b>\n<b>%s</b>: <code>%s</code>\n<b>%s</b>: <code>%s</code>",
		l("web.url.title"),
		l("web.url.input"), html.EscapeString(raw),
		l("web.url.normalized"), html.EscapeString(normalized),
	)
	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            text,
		ParseMode:       "HTML",
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	return nil
}

// Whois é o handler do comando /whois. Consulta o registro WHOIS de um domínio.
func Whois(ctx *telegohandler.Context, update telego.Update) error {
	bot := ctx.Bot()
	msg := update.Message
	l := i18n.Locale(msg.Chat)

	domain := strings.TrimSpace(utils.GetArgs(update))
	if domain == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("web.whois.usage"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	normalized := normalizeDomain(domain)
	if normalized == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            l("web.whois.invalid"),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	output, err := queryWhois(normalized)
	if err != nil || output == "" {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("web.whois.no-info"), html.EscapeString(normalized)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	parsed := parseWhoisOutput(output)
	if len(parsed) == 0 {
		bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:          telegoutil.ID(msg.Chat.ID),
			Text:            fmt.Sprintf(l("web.whois.no-info"), html.EscapeString(normalized)),
			ParseMode:       "HTML",
			ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
		})
		return nil
	}

	order := []string{"Domain Name", "Registrar", "Creation Date", "Expiration Date", "Name Servers"}
	lines := []string{fmt.Sprintf("<b>%s</b>", l("web.whois.title"))}
	for _, key := range order {
		value, ok := parsed[key]
		if !ok || value == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("<b>%s</b>: <code>%s</code>",
			html.EscapeString(key), html.EscapeString(value)))
	}

	bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:          telegoutil.ID(msg.Chat.ID),
		Text:            strings.Join(lines, "\n"),
		ParseMode:       "HTML",
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	return nil
}
