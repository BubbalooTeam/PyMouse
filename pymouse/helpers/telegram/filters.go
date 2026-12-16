package telegram

import (
	"context"
	"errors"
	"pymouse/pymouse/config"
	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/middlewares"
	"strings"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	th "github.com/mymmrac/telego/telegohandler"
)

func IsChatSendPermissionError(err error) bool {
	var apiErr *telegoapi.Error
	if !errors.As(err, &apiErr) || (apiErr.ErrorCode != 400 && apiErr.ErrorCode != 403) {
		return false
	}
	description := strings.ToLower(apiErr.Description)
	for _, reason := range []string{
		"bot was blocked by the user", "bot was kicked", "bot is not a member",
		"not enough rights", "have no rights", "chat_write_forbidden",
		"bot can't send messages", "bot can\u2019t send messages", "user is deactivated",
		"chat not found", "not enough permissions",
	} {
		if strings.Contains(description, reason) {
			return true
		}
	}
	return false
}

func Media(name string) th.Predicate {
	entry, registered := middlewares.Media.Get(name)
	return func(_ context.Context, update telego.Update) bool {
		if !registered || update.Message == nil {
			return false
		}
		return repositories.IsAutoMediaEnabled(
			update.Message.Chat.ID,
			entry.Key,
			entry.DefaultEnabled,
			update.Message.Chat.Type == telego.ChatTypePrivate,
		)
	}
}

func DisableAbleHandle(module, feature string) th.Predicate {
	return func(_ context.Context, update telego.Update) bool {
		var chatID int64
		if update.Message != nil {
			chatID = update.Message.Chat.ID
		} else if update.CallbackQuery != nil && update.CallbackQuery.Message != nil {
			chatID = update.CallbackQuery.Message.GetChat().ID
		}
		return chatID == 0 || middlewares.Control.IsEnabled(chatID, module, feature)
	}
}

func Command(cmd string, botUsername string) th.Predicate {
	prefixes := []string{"/", "!"}
	cmd = strings.ToLower(cmd)

	return func(ctx context.Context, update telego.Update) bool {
		var mention string

		if update.Message == nil {
			return false
		}

		text := strings.TrimSpace(update.Message.Text)
		if text == "" {
			return false
		}

		text = strings.ToLower(text)

		parts := strings.Fields(text)
		if len(parts) == 0 {
			return false
		}

		command := parts[0]

		if i := strings.Index(command, "@"); i != -1 {
			mention = command[i+1:]
			command = command[:i]
		}

		botUsername = strings.ToLower(botUsername)
		if mention != "" && mention != botUsername {
			return false
		}

		for _, p := range prefixes {
			if command == p+cmd {
				return true
			}
		}

		return false
	}
}

func IsDeveloper() th.Predicate {
	return func(ctx context.Context, update telego.Update) bool {
		if update.Message != nil {
			return update.Message.From.ID == config.OwnerID
		}

		if update.CallbackQuery != nil {
			return update.CallbackQuery.From.ID == config.OwnerID
		}

		return false
	}
}
