package server

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/ops"
	"github.com/sirupsen/logrus"
)

// loopNotification matches what web/public/sw.js reads.
type loopNotification struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	URL    string `json:"url"`
	Tag    string `json:"tag"`
	Status string `json:"status"`
}

// newLoopNotifier tells the phone that a loop proposal waits for a decision,
// through the browser push subscriptions and the ntfy topic already used by
// the ops alerts. TMUXATLAS_LOOPS_NOTIFY=off disables it.
func newLoopNotifier(opts *Options) func(title, body string) {
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("TMUXATLAS_LOOPS_NOTIFY"))); v == "off" || v == "false" || v == "0" {
		return nil
	}
	logger := logrus.WithField("component", "loops-notify")
	var ntfy *ops.NtfyNotifier
	if topic := strings.TrimSpace(os.Getenv("TMUXATLAS_NTFY_URL")); topic != "" {
		click := strings.TrimRight(opts.PublicURL, "/") + "/loops"
		n, err := ops.NewNtfyNotifier(topic, os.Getenv("TMUXATLAS_NTFY_TOKEN"), click)
		if err != nil {
			logger.WithError(err).Warn("ntfy désactivé pour les boucles")
		} else {
			ntfy = n
		}
	}
	if opts.PushSender == nil && ntfy == nil {
		return nil
	}
	return func(title, body string) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		now := time.Now()
		if opts.PushSender != nil {
			payload := loopNotification{Title: title, Body: body, URL: "/loops", Tag: "loops:" + now.Format(time.RFC3339Nano), Status: "firing"}
			if err := opts.PushSender.Broadcast(ctx, payload, time.Hour, "normal"); err != nil {
				logger.WithError(err).Debug("notification push des boucles non envoyée")
			}
		}
		if ntfy != nil {
			n := ops.Notification{Key: "loops", Kind: "firing", Severity: "info", Title: title, Body: body, At: now}
			if err := ntfy.Notify(ctx, n); err != nil {
				logger.WithError(err).Warn("notification ntfy des boucles non envoyée")
			}
		}
	}
}
