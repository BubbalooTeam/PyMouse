package gsmarena

import (
	"fmt"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/helpers/utils"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/patrickmn/go-cache"
	"github.com/sirupsen/logrus"
)

var searchCache = cache.New(15*time.Minute, 30*time.Minute)

func DeviceSearch(ctx *th.Context, update telego.Update) error {
	bot := ctx.Bot()
	l := i18n.Locale(update.Message.Chat)
	query := strings.TrimSpace(utils.GetArgs(update))

	if query == "" {
		return sendDeviceReply(ctx, update, l("gsmarena.reason.device-not-provided"))
	}

	search, err := searchDevice(query)
	if err != nil {
		logrus.Errorf("GSMArena device search failed for query %q: %v", query, err)
		return sendDeviceReply(ctx, update, l("gsmarena.reason.search-failed"))
	}
	searchResult := search.Results
	totalResults := len(searchResult)
	switch totalResults {

	case 0:
		return sendDeviceReply(ctx, update, l("gsmarena.reason.device-not-found"))

	case 1:
		deviceSpecs, err := fetchDevice(searchResult[0].ID, true)
		if err != nil {
			logrus.Errorf("GSMArena device fetch failed for %s: %v", searchResult[0].ID, err)
			return sendDeviceReply(ctx, update, deviceFetchErrorMessage(l, err, false))
		}
		formattedMsg := formatGSMarenaMessage(deviceSpecs, l)

		_, err = bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:    telegoutil.ID(update.Message.Chat.ID),
			Text:      formattedMsg,
			ParseMode: "HTML",
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
		})
		return err

	default:
		searchID := uuid.NewString()[:5]
		searchCache.Set(searchID, searchResult, cache.DefaultExpiration)

		btns := GSMarenaCreateKeyboard(
			searchResult,
			int(update.Message.From.ID),
			searchID,
			1,
		)

		_, err := bot.SendMessage(ctx, &telego.SendMessageParams{
			ChatID:    telegoutil.ID(update.Message.Chat.ID),
			Text:      fmt.Sprintf(l("gsmarena.reason.device-lister"), totalResults, query),
			ParseMode: "HTML",
			ReplyParameters: &telego.ReplyParameters{
				MessageID: update.Message.MessageID,
			},
			ReplyMarkup: btns,
		})
		return err
	}
}

func DeviceSearchPagination(ctx *th.Context, update telego.Update) error {
	bot := ctx.Bot()
	callback := update.CallbackQuery
	if callback == nil || callback.Message == nil {
		return answerDeviceCallback(ctx, callback, "This pagination button is no longer available.", true)
	}
	l := i18n.Locale(update.CallbackQuery.Message.GetChat())

	parts := strings.Split(callback.Data, "|")
	if len(parts) != 4 {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.invalid-selection"), true)
	}

	page, err := strconv.Atoi(parts[1])
	if err != nil || page < 1 {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.invalid-selection"), true)
	}
	userID, err := strconv.Atoi(parts[2])
	if err != nil {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.invalid-selection"), true)
	}
	searchID := parts[3]

	if int(callback.From.ID) != userID {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.not-for-you"), true)
	}

	cached, found := searchCache.Get(searchID)
	if !found {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.search-expired"), true)
	}

	results, ok := cached.([]GSMArenaDeviceSearchResult)
	if !ok || len(results) == 0 {
		searchCache.Delete(searchID)
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.search-expired"), true)
	}

	btns := GSMarenaCreateKeyboard(results, userID, searchID, page)

	_, err = bot.EditMessageReplyMarkup(ctx, &telego.EditMessageReplyMarkupParams{
		ChatID:      telegoutil.ID(callback.Message.GetChat().ID),
		MessageID:   callback.Message.GetMessageID(),
		ReplyMarkup: btns,
	})
	if err != nil {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.update-failed"), true)
	}

	return answerDeviceCallback(ctx, callback, "", false)
}

func DeviceSearchSelect(ctx *th.Context, update telego.Update) error {
	bot := ctx.Bot()
	callback := update.CallbackQuery
	if callback == nil || callback.Message == nil {
		return answerDeviceCallback(ctx, callback, "This selection is no longer available.", true)
	}
	l := i18n.Locale(update.CallbackQuery.Message.GetChat())

	parts := strings.Split(callback.Data, "|")
	if len(parts) != 4 {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.invalid-selection"), true)
	}

	deviceID := parts[1]

	userID, err := strconv.Atoi(parts[2])
	if err != nil {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.invalid-selection"), true)
	}

	searchID := parts[3]

	if int(callback.From.ID) != userID {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.not-for-you"), true)
	}

	cached, found := searchCache.Get(searchID)
	if !found {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.search-expired"), true)
	}
	results, ok := cached.([]GSMArenaDeviceSearchResult)
	if !ok || !containsSearchedDevice(results, deviceID) {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.invalid-selection"), true)
	}

	deviceSpecs, err := fetchDevice(deviceID, true)
	if err != nil {
		logrus.Errorf("GSMArena device fetch failed for %s: %v", deviceID, err)
		return answerDeviceCallback(ctx, callback, deviceFetchErrorMessage(l, err, true), true)
	}
	formattedMsg := formatGSMarenaMessage(deviceSpecs, l)

	msg := callback.Message
	_, err = bot.EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:    telegoutil.ID(msg.GetChat().ID),
		MessageID: msg.GetMessageID(),
		Text:      formattedMsg,
		ParseMode: "HTML",
	})
	if err != nil {
		return answerDeviceCallback(ctx, callback, l("gsmarena.checkers.update-failed"), true)
	}

	searchCache.Delete(searchID)
	return answerDeviceCallback(ctx, callback, "", false)
}

func sendDeviceReply(ctx *th.Context, update telego.Update, message string) error {
	_, err := ctx.Bot().SendMessage(ctx, &telego.SendMessageParams{
		ChatID:    telegoutil.ID(update.Message.Chat.ID),
		Text:      message,
		ParseMode: "HTML",
		ReplyParameters: &telego.ReplyParameters{
			MessageID: update.Message.MessageID,
		},
	})
	return err
}

func answerDeviceCallback(ctx *th.Context, callback *telego.CallbackQuery, message string, showAlert bool) error {
	if callback == nil {
		return nil
	}
	return ctx.Bot().AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: callback.ID,
		Text:            message,
		ShowAlert:       showAlert,
	})
}

func deviceFetchErrorMessage(l func(string) string, err error, callback bool) string {
	if strings.Contains(err.Error(), "[TooManyRequests]") || strings.Contains(err.Error(), "(429)") {
		if callback {
			return l("gsmarena.checkers.rate-limited")
		}
		return l("gsmarena.reason.rate-limited")
	}
	if callback {
		return l("gsmarena.checkers.device-fetch-failed")
	}
	return l("gsmarena.reason.device-fetch-failed")
}

func containsSearchedDevice(results []GSMArenaDeviceSearchResult, deviceID string) bool {
	for _, result := range results {
		if result.ID == deviceID {
			return true
		}
	}
	return false
}
