package news

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/cron"
	"prebell/api/internal/impact"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/llm"
	"prebell/api/internal/modules"
	"prebell/api/internal/news"
	"prebell/api/internal/newspicks"
)

// Tests only: limit news_impact and news_picks to these news_item ids / users (nil in production = all).
// A DB test sets testOnlyNews to []int64{-1} so the jobs never mark or fan out real news.
var (
	testOnlyNews  []int64
	testOnlyUsers []uuid.UUID
)

// Jobs (PROJECT_SCOPE §16, docs/data-sources.md):
//   - news_fetch   every 15 min: RSS feeds + NSE (+ BSE) announcements → news_item / filing, matched by code.
//   - news_google  every 15 min, offset by one tick: Google News per held/starred company (≤ 8 per run,
//     each company at most every 45 min).
//   - news_impact  every tick: items touching a held/starred company → AI impact (if an AI key is set;
//     on Gemini's free tier capped per day, see internal/llm/limit.go)
//     → alert_event outbox rows + morning brief items. Without a key the alerts still go out (code-only)
//     and job_run records 'skipped' with the reason.
//   - news_brief_events 07:30 trading days: board meetings / ex-dates today → morning brief 'events'.
//   - news_picks   every tick: code pre-filter over new stories on any liquid listed stock → impact
//     analyst (ModelFast, ≤ 5 per tick, ≤ NEWS_PICKS_DAILY_CAP a day, default 25) → news_pick + alerts
//     for opted-in users (≤ 5 a day each). Without an AI key only the pre-filter runs and the job records
//     'skipped'.
func Jobs(d *modules.Deps) []cron.Job {
	var jobs []cron.Job
	store := &news.Store{Pool: d.Pool}
	newPipeline := func() *news.Pipeline {
		p := news.NewPipeline(store, d.Cfg.Location)
		if a, err := impact.NewAIAnalyst(d.Pool); err == nil {
			p.Resolve = a.ResolveAmbiguous
		}
		return p
	}

	jobs = append(jobs, cron.Job{
		Name:    "news_fetch",
		Due:     cron.EveryNMinutes(15),
		Timeout: 100 * time.Second,
		Run: func(ctx context.Context) (int, any, error) {
			p := newPipeline()
			detail := map[string]any{}
			total := 0
			feeds, err := p.RunFeeds(ctx)
			for k, v := range feeds {
				detail[k] = v
				total += v.New
			}
			if err != nil {
				return total, detail, err
			}
			nse, err := p.RunNSE(ctx)
			detail["nse_announcements"] = nse
			total += nse.New
			if err != nil {
				return total, detail, err
			}
			bse, err := p.RunBSE(ctx)
			detail["bse_announcements"] = bse
			total += bse.New
			return total, detail, err
		},
	})

	jobs = append(jobs, cron.Job{
		Name: "news_google",
		Due: func(_ context.Context, now time.Time) (bool, error) {
			m := (now.Hour()*60 + now.Minute()) % 15
			return m >= 5 && m < 10, nil
		},
		Timeout: 60 * time.Second,
		Run: func(ctx context.Context) (int, any, error) {
			st, err := newPipeline().RunGoogleNews(ctx, 8, 45*time.Minute)
			return st.New, st, err
		},
	})

	jobs = append(jobs, cron.Job{
		Name:    "news_impact",
		Due:     cron.EveryTick(),
		Timeout: 90 * time.Second,
		Run: func(ctx context.Context) (int, any, error) {
			pr := &impact.Processor{Pool: d.Pool, Cal: d.Cal, Loc: d.Cfg.Location, OnlyNews: testOnlyNews}
			a, err := impact.NewAIAnalyst(d.Pool)
			if err == nil {
				pr.Analyst = a
			} else if !errors.Is(err, llm.ErrNotConfigured) {
				return 0, nil, err
			}
			// Gemini free tier: cap AI calls per IST day (llm.DailyCap); past it, alerts go out code-only.
			capNote := ""
			if a != nil {
				if left, capped := a.C.DailyCallsLeft(ctx, "impact"); capped {
					if left == 0 || llm.QuotaExhausted(a.C.FastModel()) {
						pr.Analyst, capNote = nil, "Gemini free-tier daily AI budget used up"
					} else if left < 6 {
						pr.MaxAI = left
					}
				}
			}
			st, err := pr.Run(ctx, 300)
			if err != nil {
				return st.Alerts, st, err
			}
			if capNote != "" {
				return st.Alerts, st, jobrun.Skip(fmt.Sprintf("AI impact analysis skipped: %s (%d items, %d code-only alerts, %d brief items)",
					capNote, st.Items, st.Alerts, st.BriefItems))
			}
			if pr.Analyst == nil {
				return st.Alerts, st, jobrun.Skip(fmt.Sprintf("AI impact analysis skipped: no AI key set (%d items, %d code-only alerts, %d brief items)",
					st.Items, st.Alerts, st.BriefItems))
			}
			return st.Alerts, st, nil
		},
	})

	jobs = append(jobs, cron.Job{
		Name:    "news_brief_events",
		Due:     cron.OnTradingDays(d.Cal, cron.DailyAt(7, 30)),
		Timeout: 30 * time.Second,
		Run: func(ctx context.Context) (int, any, error) {
			n, err := impact.AddEventBriefs(ctx, d.Pool, time.Now().In(d.Cfg.Location))
			return n, map[string]int{"brief_items": n}, err
		},
	})
	jobs = append(jobs, picksJob(d))
	return jobs
}

func picksJob(d *modules.Deps) cron.Job {
	return cron.Job{
		Name:    "news_picks",
		Due:     cron.EveryTick(),
		Timeout: 90 * time.Second,
		Run: func(ctx context.Context) (int, any, error) {
			r := &newspicks.Runner{Pool: d.Pool, Cal: d.Cal, Loc: d.Cfg.Location, Cfg: newspicks.ConfigFromEnv(), OnlyNews: testOnlyNews, OnlyUsers: testOnlyUsers}
			a, err := impact.NewAIAnalyst(d.Pool)
			if err == nil {
				r.Analyst = a
			} else if !errors.Is(err, llm.ErrNotConfigured) {
				return 0, nil, err
			}
			st, err := r.Run(ctx)
			return st.Picks, st, err
		},
	}
}
