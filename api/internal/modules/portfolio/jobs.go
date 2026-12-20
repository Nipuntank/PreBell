package portfolio

import (
	"context"
	"time"

	"prebell/api/internal/cron"
	"prebell/api/internal/modules"
	"prebell/api/internal/portfoliodb"
)

// Jobs:
//   - portfolio_corporate_actions: apply split/bonus rows from corporate_action to holdings and lots,
//     once per action; 07:00 (before the market opens) and 20:00 (after the day's data jobs).
func Jobs(d *modules.Deps) []cron.Job {
	return []cron.Job{{
		Name: "portfolio_corporate_actions",
		Due: func(ctx context.Context, now time.Time) (bool, error) {
			a, _ := cron.DailyAt(7, 0)(ctx, now)
			b, _ := cron.DailyAt(20, 0)(ctx, now)
			return a || b, nil
		},
		Timeout: 3 * time.Minute,
		Run: func(ctx context.Context) (int, any, error) {
			n, err := portfoliodb.ApplyCorporateActions(ctx, d.Pool, d.Q, portfoliodb.Today(d.Cfg.Location))
			return n, map[string]int{"applied": n}, err
		},
	}}
}
