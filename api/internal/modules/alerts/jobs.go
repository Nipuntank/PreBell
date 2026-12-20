package alerts

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"prebell/api/internal/alerts"
	"prebell/api/internal/cron"
	"prebell/api/internal/modules"
	"prebell/api/internal/telegram"
)

// Jobs (IST, PROJECT_SCOPE.md §16). Evaluators run before the sender (modules.TickOrder) so an alert
// created on a tick goes out on the same tick.
//
//	alert_eval_live     every tick, 9:15–15:30 trading days   holding/starred moves, targets, portfolio move (live quotes)
//	alert_eval_eod      trading days from 19:30, and again     same rules on EOD closes + 52-week highs/lows
//	                    after each later bhavcopy load         (evening_chain loads it in the background)
//	alert_eval_nav      23:55 + 06:30 daily (after AMFI)       MF NAV drop
//	alert_eval_metals   13:00 + 18:00 Mon–Fri (after IBJA)     gold / silver move
//	alert_sender        every tick                             sends queued alert_event rows (skipped without a bot token)
//
// The morning / evening briefs are the briefs module.
func Jobs(d *modules.Deps) []cron.Job {
	cfg := telegram.ConfigFromEnv()
	loc := d.Cfg.Location
	ev := &alerts.Evaluator{Q: d.Q, Loc: loc}
	eng := &alerts.Engine{Q: d.Q, Cfg: cfg, Loc: loc, Limiter: alerts.Shared}
	if d.Pool != nil {
		eng.Enrich = alerts.Chain(alerts.ScoreEnricher(d.Pool), alerts.AdviceEnricher(d.Pool, loc))
	}
	if cfg.Enabled() {
		eng.Sender = telegram.NewClient(cfg)
	}
	now := func() time.Time { return time.Now().In(loc) }
	return []cron.Job{
		{
			Name: "alert_eval_live", Due: cron.DuringMarketHours(d.Cal), Timeout: 90 * time.Second,
			Run: func(ctx context.Context) (int, any, error) {
				n1, s1, err := ev.Prices(ctx, now(), "live")
				if err != nil {
					return 0, nil, err
				}
				n2, s2, err := ev.Portfolio(ctx, now())
				if err != nil {
					return n1, s1, err
				}
				return n1 + n2, map[string]any{"prices": s1, "portfolio": s2}, nil
			},
		},
		{
			Name: "alert_eval_eod", Due: eodDue(d), Timeout: 2 * time.Minute,
			Run: func(ctx context.Context) (int, any, error) {
				n1, s1, err := ev.Prices(ctx, now(), "eod")
				if err != nil {
					return 0, nil, err
				}
				n2, s2, err := ev.Portfolio(ctx, now())
				if err != nil {
					return n1, s1, err
				}
				return n1 + n2, map[string]any{"prices": s1, "portfolio": s2}, nil
			},
		},
		{
			Name: "alert_eval_nav", Due: anyOf(cron.DailyAt(23, 55), cron.DailyAt(6, 30)), Timeout: 2 * time.Minute,
			Run: func(ctx context.Context) (int, any, error) { return ev.NavDrops(ctx, now()) },
		},
		{
			Name: "alert_eval_metals", Due: weekdays(anyOf(cron.DailyAt(13, 0), cron.DailyAt(18, 0))),
			Run: func(ctx context.Context) (int, any, error) { return ev.Metals(ctx, now()) },
		},
		{
			Name: "alert_sender", Due: cron.EveryTick(), Timeout: 90 * time.Second,
			Run: func(ctx context.Context) (int, any, error) {
				n, st, err := eng.Run(ctx, now())
				return n, st, err
			},
		},
	}
}

// rowQuerier is the QueryRow of a pool or a transaction (tests use a rolled-back transaction).
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// eodDue: trading days from 19:30 IST. It fires on the first tick of the window (as DailyAt(19, 30) did) and
// again whenever a bhavcopy load finished after the last evaluation: evening_chain loads the day's prices in
// the background, often a tick after 19:30, or hours later when the machine was asleep. Re-runs are safe:
// alert dedupe keys carry the price date. Without a pool it is plain 19:30.
func eodDue(d *modules.Deps) func(context.Context, time.Time) (bool, error) {
	if d.Pool == nil {
		return cron.OnTradingDays(d.Cal, cron.DailyAt(19, 30))
	}
	return cron.OnTradingDays(d.Cal, func(ctx context.Context, now time.Time) (bool, error) {
		return eodPending(ctx, d.Pool, now)
	})
}

func eodPending(ctx context.Context, q rowQuerier, now time.Time) (bool, error) {
	open := time.Date(now.Year(), now.Month(), now.Day(), 19, 30, 0, 0, now.Location())
	if now.Before(open) {
		return false, nil
	}
	var due bool
	err := q.QueryRow(ctx, `
		select coalesce((select max(started_at) from job_run where job_name = 'alert_eval_eod'), '-infinity')
		     < greatest($1::timestamptz,
		                coalesce((select max(finished_at) from job_run where job_name = 'bhavcopy' and status = 'ok'),
		                         '-infinity'))`, open).Scan(&due)
	return due, err
}

func anyOf(fs ...func(context.Context, time.Time) (bool, error)) func(context.Context, time.Time) (bool, error) {
	return func(ctx context.Context, now time.Time) (bool, error) {
		for _, f := range fs {
			if ok, err := f(ctx, now); err != nil || ok {
				return ok, err
			}
		}
		return false, nil
	}
}

func weekdays(inner func(context.Context, time.Time) (bool, error)) func(context.Context, time.Time) (bool, error) {
	return func(ctx context.Context, now time.Time) (bool, error) {
		if wd := now.Weekday(); wd == time.Saturday || wd == time.Sunday {
			return false, nil
		}
		return inner(ctx, now)
	}
}
