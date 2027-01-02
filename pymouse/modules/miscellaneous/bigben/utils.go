package bigben

import (
	"context"
	"strings"
	"sync"
	"time"

	"pymouse/pymouse/database/repositories"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"

	"github.com/go-co-op/gocron/v2"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

var (
	bigBenSchedulerMu sync.Mutex
	bigBenScheduler   gocron.Scheduler
)

func StartScheduler(bot *telego.Bot) error {
	location := time.UTC

	scheduler, err := gocron.NewScheduler(gocron.WithLocation(location))
	if err != nil {
		return err
	}
	if _, err := scheduler.NewJob(
		gocron.CronJob("0 * * * *", false),
		gocron.NewTask(sendBigBenChimes, bot, location),
	); err != nil {
		_ = scheduler.Shutdown()
		return err
	}

	bigBenSchedulerMu.Lock()
	if bigBenScheduler != nil {
		bigBenSchedulerMu.Unlock()
		_ = scheduler.Shutdown()
		return nil
	}
	bigBenScheduler = scheduler
	bigBenSchedulerMu.Unlock()

	scheduler.Start()
	return nil
}

func sendBigBenChimes(bot *telego.Bot, location *time.Location) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	for _, chat := range repositories.GetAllChats() {
		if ctx.Err() != nil {
			logrus.Warn("BIG BEN chimes job timed out before finishing all chats")
			return
		}
		if chat.ChatID >= 0 || !middlewares.Control.IsEnabled(chat.ChatID, "miscellaneous", "bigben.bigben") {
			continue
		}

		timezone := repositories.GetChatBigBenTimezone(chat.ChatID)
		if timezone == "" {
			timezone = defaultBigBenTimezone
		}
		chatLocation, err := time.LoadLocation(timezone)
		if err != nil {
			chatLocation = location
		}

		hour := time.Now().In(chatLocation).Hour() % 12
		if hour == 0 {
			hour = 12
		}
		bongs := strings.TrimSpace(strings.Repeat("BONG ", hour))
		msgCtx, msgCancel := context.WithTimeout(ctx, 15*time.Second)
		if _, err := bot.SendMessage(msgCtx, &telego.SendMessageParams{
			ChatID: telegoutil.ID(chat.ChatID),
			Text:   bongs,
		}); err != nil {
			logrus.Errorf("Failed to send BIG BEN chimes to chat %d: %v", chat.ChatID, err)
			if telegram.IsChatSendPermissionError(err) {
				repositories.SetBotFeatureEnabled(chat.ChatID, "miscellaneous.bigben", false, false, true)
				logrus.Infof("Disabled BIG BEN in chat %d after Telegram denied message delivery", chat.ChatID)
			}
		}
		msgCancel()
	}
}

func StopScheduler() {
	bigBenSchedulerMu.Lock()
	scheduler := bigBenScheduler
	bigBenScheduler = nil
	bigBenSchedulerMu.Unlock()

	if scheduler != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := scheduler.ShutdownWithContext(ctx); err != nil {
			logrus.Errorf("Failed to stop BIG BEN scheduler: %v", err)
		}
	}
}
