package config

import (
	"errors"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/sirupsen/logrus"
)

func TestSentryEventHookCapturesErrorEvent(t *testing.T) {
	transport := &sentry.MockTransport{}
	client, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:       "https://public@example.ingest.sentry.io/1",
		Transport: transport,
	})
	if err != nil {
		t.Fatalf("create Sentry client: %v", err)
	}
	defer client.Close()

	hook := &sentryEventHook{client: client, hub: sentry.NewHub(client, sentry.NewScope())}
	entry := &logrus.Entry{
		Logger:  logrus.New(),
		Data:    logrus.Fields{logrus.ErrorKey: errors.New("database unavailable")},
		Time:    time.Now(),
		Level:   logrus.ErrorLevel,
		Message: "database operation failed",
	}
	if err := hook.Fire(entry); err != nil {
		t.Fatalf("capture Sentry event: %v", err)
	}

	events := transport.Events()
	if len(events) != 1 {
		t.Fatalf("expected one Sentry event, got %d", len(events))
	}
	if events[0].Message != entry.Message {
		t.Errorf("event message = %q, want %q", events[0].Message, entry.Message)
	}
	if events[0].Level != sentry.LevelError {
		t.Errorf("event level = %q, want %q", events[0].Level, sentry.LevelError)
	}
	if len(events[0].Exception) == 0 {
		t.Error("expected error details to be attached as an exception")
	}
}