package briefs

import (
	"context"
	"time"

	"prebell/api/internal/briefs"
	"prebell/api/internal/cron"
	"prebell/api/internal/modules"
	"prebell/api/internal/telegram"
)

// Jobs (IST, trading days):
//
//	brief_morning   8:30    morning brief
//	brief_evening   16:00   evening wrap
//
// Without a bot token SendDue records the job as skipped.
func Jobs(d *modules.Deps) []cron.Job {
	cfg := telegram.ConfigFromEnv()
	loc := d.Cfg.Location
	var sender briefs.Sender
	if cfg.Enabled() {
		sender = telegram.NewClient(cfg)
	}
	bb := &briefs.Builder{Q: d.Q, Loc: loc, Cfg: cfg}
	now := func() time.Time { return time.Now().In(loc) }
	return []cron.Job{
		{
			Name: "brief_morning", Due: cron.OnTradingDays(d.Cal, cron.DailyAt(8, 30)), Timeout: 2 * time.Minute,
			Run: func(ctx context.Context) (int, any, error) {
				return briefs.SendDue(ctx, bb, sender, briefs.Morning, now())
			},
		},
		{
			Name: "brief_evening", Due: cron.OnTradingDays(d.Cal, cron.DailyAt(16, 0)), Timeout: 2 * time.Minute,
			Run: func(ctx context.Context) (int, any, error) {
				return briefs.SendDue(ctx, bb, sender, briefs.Evening, now())
			},
		},
	}
}
