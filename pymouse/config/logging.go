package config

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/sirupsen/logrus"
)

type CustomFormatter struct {
	DisableColors bool
}

type fileHook struct {
	Writer    io.Writer
	Formatter logrus.Formatter
}

const (
	TimeLogFormatter = "02/01/2006 15:04:05"
)

type sentryEventHook struct {
	client *sentry.Client
	hub    *sentry.Hub
}

func (hook *sentryEventHook) Levels() []logrus.Level {
	return []logrus.Level{logrus.WarnLevel, logrus.ErrorLevel, logrus.FatalLevel, logrus.PanicLevel}
}

func (hook *sentryEventHook) Fire(entry *logrus.Entry) error {
	level := sentry.LevelError
	switch entry.Level {
	case logrus.WarnLevel:
		level = sentry.LevelWarning
	case logrus.FatalLevel, logrus.PanicLevel:
		level = sentry.LevelFatal
	}

	event := hook.client.EventFromMessage(entry.Message, level)
	event.Timestamp = entry.Time
	if len(entry.Data) > 0 {
		event.Contexts["log"] = sentry.Context(entry.Data)
	}
	if err, ok := entry.Data[logrus.ErrorKey].(error); ok {
		event.SetException(err, -1)
	}
	hook.hub.CaptureEvent(event)
	return nil
}

func (hook *sentryEventHook) Flush(timeout time.Duration) bool {
	return hook.client.Flush(timeout)
}

var sentryHook *sentryEventHook

func (hook *fileHook) Levels() []logrus.Level {
	return logrus.AllLevels
}

func (hook *fileHook) Fire(entry *logrus.Entry) error {
	line, err := hook.Formatter.Format(entry)
	if err != nil {
		return err
	}
	_, err = hook.Writer.Write(line)
	return err
}

func (f *CustomFormatter) Format(entry *logrus.Entry) ([]byte, error) {
	var levelColor string
	if !f.DisableColors {
		switch entry.Level {
		case logrus.DebugLevel:
			levelColor = "\033[36m"
		case logrus.InfoLevel:
			levelColor = "\033[32m"
		case logrus.WarnLevel:
			levelColor = "\033[33m"
		case logrus.ErrorLevel, logrus.FatalLevel, logrus.PanicLevel:
			levelColor = "\033[31m"
		default:
			levelColor = "\033[37m"
		}
	}

	log := fmt.Sprintf(
		"%s%s\033[0m | %s | %s:%s | %s | %s\n",
		levelColor,
		strings.ToUpper(entry.Level.String()),
		entry.Time.Format(TimeLogFormatter),
		fmt.Sprintf("\033[35m%s\033[0m", entry.Caller.File),
		fmt.Sprintf("\033[35m%d\033[0m", entry.Caller.Line),
		fmt.Sprintf("\033[34m%s\033[0m", entry.Caller.Function),
		entry.Message,
	)
	if f.DisableColors {
		log = fmt.Sprintf(
			"%s | %s | %s:%d | %s | %s\n",
			strings.ToUpper(entry.Level.String()),
			entry.Time.Format(TimeLogFormatter),
			entry.Caller.File,
			entry.Caller.Line,
			entry.Caller.Function,
			entry.Message,
		)
	}
	return []byte(log), nil
}

func ConfigureLogging() error {
	file, err := os.OpenFile("PyMouse.log", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0666)
	if err != nil {
		logrus.Errorf("Error in opening the Log file: %v", err)
		return err
	}

	// Add Logrus Hooks
	logrus.AddHook(&fileHook{Writer: file, Formatter: &CustomFormatter{DisableColors: true}})
	logrus.AddHook(&fileHook{Writer: os.Stdout, Formatter: &CustomFormatter{DisableColors: false}})

	// Setting Logrus configuration
	logrus.SetOutput(io.Discard)
	logrus.SetLevel(logrus.InfoLevel)
	logrus.SetReportCaller(true)
	logrus.SetFormatter(&CustomFormatter{})
	return nil
}

func ConfigureSentry() error {
	dsn := strings.TrimSpace(os.Getenv("SENTRY_DSN"))
	if dsn == "" {
		return nil
	}

	client, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:              dsn,
		Environment:      strings.TrimSpace(os.Getenv("SENTRY_ENVIRONMENT")),
		Release:          strings.TrimSpace(os.Getenv("SENTRY_RELEASE")),
		AttachStacktrace: true,
	})
	if err != nil {
		return err
	}

	hook := &sentryEventHook{client: client, hub: sentry.NewHub(client, sentry.NewScope())}
	sentryHook = hook
	logrus.AddHook(hook)
	logrus.RegisterExitHandler(func() {
		FlushSentry(2 * time.Second)
	})
	return nil
}

func FlushSentry(timeout time.Duration) bool {
	if sentryHook == nil {
		return true
	}
	return sentryHook.Flush(timeout)
}
