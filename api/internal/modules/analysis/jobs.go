package analysis

import (
	"context"
	"time"

	"prebell/api/internal/analysis/store"
	"prebell/api/internal/cron"
	"prebell/api/internal/modules"
)

// Jobs (IST):
//   - p6_snapshots        23:50 daily   — tonight's portfolio_snapshot per user (after the 23:30 AMFI NAV
//     job) + refresh of the backfilled rows for the last 400 days (risk metrics read them).
//   - p6_screens_notices  20:45 trading days — saved-screen "new matches" + upcoming-dividend and
//     allocation-drift notices → alert_event (digest); the alerts module delivers them.
//
// The job names keep their historical p6_ prefix: they are the job_run.job_name values.
func Jobs(d *modules.Deps) []cron.Job {
	st := store.New(d.Pool, d.Q, d.Cfg.Location)
	return []cron.Job{
		{
			Name:    "p6_snapshots",
			Due:     cron.DailyAt(23, 50),
			Timeout: 8 * time.Minute,
			Run: func(ctx context.Context) (int, any, error) {
				return snapshotsJob(ctx, st)
			},
		},
		{
			Name:    "p6_screens_notices",
			Due:     cron.OnTradingDays(d.Cal, cron.DailyAt(20, 45)),
			Timeout: 5 * time.Minute,
			Run: func(ctx context.Context) (int, any, error) {
				return screensNoticesJob(ctx, st)
			},
		},
	}
}

// snapshotsJob writes tonight's snapshot and refreshes the backfill for every user with holdings.
func snapshotsJob(ctx context.Context, st *store.Store) (int, any, error) {
	users, err := st.UsersWithHoldings(ctx)
	if err != nil {
		return 0, nil, err
	}
	live, back := 0, 0
	errs := map[string]string{}
	for _, u := range users {
		if err := st.WriteLiveSnapshot(ctx, u); err != nil {
			errs[u.String()] = err.Error()
			continue
		}
		live++
		n, err := st.Backfill(ctx, u, 400)
		if err != nil {
			errs[u.String()] = err.Error()
		}
		back += n
	}
	return live + back, map[string]any{"users": len(users), "live": live, "backfilledRows": back, "errors": errs}, nil
}

// screensNoticesJob runs the saved-screen alerts and queues dividend / drift notices for every user.
func screensNoticesJob(ctx context.Context, st *store.Store) (int, any, error) {
	sa, err := st.DailyScreenAlerts(ctx)
	if err != nil {
		return 0, nil, err
	}
	users, err := st.UsersWithHoldings(ctx)
	if err != nil {
		return 0, nil, err
	}
	var divs, drift int
	for _, u := range users {
		ns, err := st.QueueNotices(ctx, u)
		if err != nil {
			return 0, nil, err
		}
		divs += ns.Dividends
		drift += ns.Drift
	}
	return sa.Alerts + divs + drift, map[string]any{"screens": sa, "dividendNotices": divs, "driftNotices": drift}, nil
}
