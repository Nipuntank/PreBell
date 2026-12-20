package premarket

import (
	"context"
	"errors"
	"time"

	"prebell/api/internal/cron"
	"prebell/api/internal/llm"
	"prebell/api/internal/modules"
	"prebell/api/internal/premarket"
)

// Jobs (IST):
//   - premarket_outlook  trading days, first tick from 08:40 (retries until 09:15, max 3 attempts a day):
//     data pack from the DB → one ModelChat call → market_outlook (+ per-user portfolio notes, code-only)
//     → one alert_event per linked user (kind 'premarket', not_before 08:45). Skipped without an AI key.
func Jobs(d *modules.Deps) []cron.Job {
	return []cron.Job{{
		Name: "premarket_outlook",
		Due: func(ctx context.Context, now time.Time) (bool, error) {
			return premarket.Due(ctx, d.Pool, d.Cal, now)
		},
		Timeout: 3 * time.Minute,
		Run: func(ctx context.Context) (int, any, error) {
			j := &premarket.Job{Pool: d.Pool, Q: d.Q, Cal: d.Cal, Loc: d.Cfg.Location}
			c, err := llm.New(d.Pool)
			if err == nil {
				j.AI = c
			} else if !errors.Is(err, llm.ErrNotConfigured) {
				return 0, nil, err
			}
			st, err := j.Run(ctx)
			return st.Queued, st, err
		},
	}}
}
