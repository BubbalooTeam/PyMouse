package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"pymouse/pymouse"
	"pymouse/pymouse/client"
	"pymouse/pymouse/config"
	"pymouse/pymouse/database"
	"pymouse/pymouse/helpers/i18n"
	"pymouse/pymouse/middlewares"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/lrstanley/go-ytdlp"
	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
	"github.com/sirupsen/logrus"
)

func main() {
	defer config.FlushSentry(2 * time.Second)

	database.InitDB()

	logrus.Info("[CompileLocales]: Loading localization files...")
	err := i18n.CompileLocales()
	if err != nil {
		logrus.Errorf("[CompileLocales]: %v", err)
		return
	}
	logrus.Info("[CompileLocales]: All location files have been loaded.")

	logrus.Info("Creating Bot Client...")
	botClient, err := client.CreateBot(config.BotToken, config.TelegramAPIURL)
	if err != nil {
		logrus.Fatalf("Error in creating bot Client: %v", err)
	}

	chanSignal := make(chan os.Signal, 1)
	signal.Notify(chanSignal, syscall.SIGINT, syscall.SIGTERM)
	botSignal := make(chan struct{}, 1)

	ctx := context.Background()

	logrus.Info("Bot Created, Starting Get Updates of Long Polling...")

	ytdlp.MustInstall(ctx, &ytdlp.InstallOptions{})

	updates, err := client.GetUpdates(ctx, botClient, config.WebhookURL)
	if err != nil {
		logrus.Fatalf("Error in get Updates of Telegram-Bot: %v", err)
	}
	logrus.Info("GetUpdates Started With Successfully, Creating Bot Handler...")

	botHandler, err := th.NewBotHandler(botClient, updates)
	if err != nil {
		logrus.Fatalf("Error in Create NewBotHandler: %v", err)
	}
	logrus.Info("Bot Handler Created, Registering Handlers...")
	botHandler.Use(middlewares.Control.Handler)

	middlewares.NewHelp()
	handlerClass := client.NewHandler(botClient, botHandler)
	pymouse.Register(handlerClass)

	logrus.Info("Handler Registered, PyMouse is almost starting...")

	botUser, err := botClient.GetMe(ctx)
	if err != nil {
		logrus.Fatal(err)
	}

	systemName := []byte(fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH))

	go func() {
		<-chanSignal
		logrus.Info("Stopping PyMouse...")

		if config.WebhookURL != "" {
			botClient.DeleteWebhook(
				ctx,
				&telego.DeleteWebhookParams{
					DropPendingUpdates: true,
				},
			)
		}

		botHandler.Stop()
		logrus.Info("Bot handler stopped.")
		pymouse.StopSchedulers()

		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer stopCancel()
		_, err = botClient.SendMessage(
			stopCtx,
			&telego.SendMessageParams{
				ChatID: telegoutil.ID(config.LogChannelID),
				Text: fmt.Sprintf(
					"<b>🚀 PyMouse stopped!</b>\n\n<b><i>System:</i></b> <code>%s</code>\n<b><i>GoLang:</i></b> <code>%s</code>",
					strings.ReplaceAll(strings.TrimSpace(string(systemName)), "\n", ""),
					runtime.Version(),
				),
				ParseMode: "HTML",
			},
		)
		if err != nil {
			logrus.Errorf("Failed to send stop message to log channel: %v", err)
		}

		database.CloseDB()

		botSignal <- struct{}{}
	}()

	go botHandler.Start()

	var startErr error
	for attempt := 1; attempt <= 3; attempt++ {
		_, startErr = botClient.SendMessage(
			ctx,
			&telego.SendMessageParams{
				ChatID: telegoutil.ID(config.LogChannelID),
				Text: fmt.Sprintf(
					"<b>\U0001F680 PyMouse started!</b>\n\n<b><i>System:</i></b> <code>%s</code>\n<b><i>GoLang:</i></b> <code>%s</code>",
					strings.ReplaceAll(strings.TrimSpace(string(systemName)), "\n", ""),
					runtime.Version(),
				),
				ParseMode: "HTML",
			},
		)
		if startErr == nil {
			break
		}
		logrus.Warnf("Failed to send start message to log channel (attempt %d/3): %v", attempt, startErr)
		time.Sleep(time.Duration(attempt) * time.Second)
	}
	if startErr != nil {
		logrus.Fatalf("The 'LOG_CHANNEL_ID' parameter in the .env file is invalid: %v", startErr)
	}
	logrus.Info("\U0001F680 Bot Started!")
	logrus.Infof("Bot Info: %v - @%v", botUser.FirstName, botUser.Username)

	<-botSignal
	logrus.Info("Done!")
}
