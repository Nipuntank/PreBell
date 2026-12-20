package cron

import (
	"context"
	"os"
	"time"

	"prebell/api/internal/alerts"
	"prebell/api/internal/cron"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/modules"
	"prebell/api/internal/notify"
)

// Jobs:
//   - heartbeat: every tick; proves the Go side of the tick ran.
//   - job_failure_notifier: every tick; Telegrams TELEGRAM_ADMIN_CHAT_ID about job runs that failed
//     since its last run, through the alert_event outbox (the alerts engine sends; direct send if the
//     chat isn't linked). Skipped (no-op) while TELEGRAM_BOT_TOKEN / TELEGRAM_ADMIN_CHAT_ID are empty.
func Jobs(d *modules.Deps) []cron.Job {
	tg := notify.Telegram{Token: os.Getenv("TELEGRAM_BOT_TOKEN")}
	chat := os.Getenv("TELEGRAM_ADMIN_CHAT_ID")
	return []cron.Job{
		{
			Name: "heartbeat",
			Due:  cron.EveryTick(),
			Run: func(ctx context.Context) (int, any, error) {
				return 0, map[string]string{"msg": "go tick ok"}, nil
			},
		},
		{
			Name: notify.NotifierJob,
			Due:  cron.EveryTick(),
			Run: func(ctx context.Context) (int, any, error) {
				if tg.Token == "" || chat == "" {
					return 0, nil, jobrun.Skip("TELEGRAM_BOT_TOKEN / TELEGRAM_ADMIN_CHAT_ID not set")
				}
				return notify.NotifyFailures(ctx, d.Q, alerts.OutboxSender{Q: d.Q, Fallback: tg}, chat, time.Now(), d.Cfg.Location)
			},
		},
	}
}
