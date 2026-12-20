package reports

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/agent"
	"prebell/api/internal/analysis/store"
	"prebell/api/internal/cron"
	"prebell/api/internal/llm"
	"prebell/api/internal/modules"
)

// Jobs (IST):
//   - report_cleanup     hourly        reports left queued/running by a restart → failed.
//   - p6_weekly_report   Sunday 08:00  weekly brief_item sections per user (the briefs module sends the brief).
//
// It also turns on the optional AI summary paragraph of the weekly report (wireSummary).
func Jobs(d *modules.Deps) []cron.Job {
	agent.Setup(d.Pool, d.Cfg.Location)
	st := store.New(d.Pool, d.Q, d.Cfg.Location)
	wireSummary(d)
	return []cron.Job{
		{
			Name: "report_cleanup",
			Due:  cron.EveryNMinutes(60),
			Run: func(ctx context.Context) (int, any, error) {
				n, err := agent.Setup(d.Pool, d.Cfg.Location).FailStaleReports(ctx)
				return int(n), map[string]int64{"failed": n}, err
			},
		},
		{
			Name: "p6_weekly_report",
			Due: func(ctx context.Context, now time.Time) (bool, error) {
				if now.Weekday() != time.Sunday {
					return false, nil
				}
				return cron.DailyAt(8, 0)(ctx, now)
			},
			Timeout: 8 * time.Minute,
			Run: func(ctx context.Context) (int, any, error) {
				return weeklyReports(ctx, st)
			},
		},
	}
}

// weeklyReports builds and saves this week's report for every user with holdings.
func weeklyReports(ctx context.Context, st *store.Store) (int, any, error) {
	users, err := st.UsersWithHoldings(ctx)
	if err != nil {
		return 0, nil, err
	}
	date := reportDate(st.Today())
	n := 0
	errs := map[string]string{}
	for _, u := range users {
		secs, err := st.BuildWeekly(ctx, u, date)
		if err != nil {
			errs[u.String()] = err.Error()
			continue
		}
		secs = addSummary(ctx, u, secs)
		if err := st.SaveWeekly(ctx, u, date, secs); err != nil {
			errs[u.String()] = err.Error()
			continue
		}
		n += len(secs)
	}
	return n, map[string]any{"date": date.Format("2006-01-02"), "users": len(users), "errors": errs}, nil
}

const summarySystem = `You write a 2–3 sentence plain-English summary of an Indian investor's week from the facts given.
Use only the numbers provided. Neutral tone. Do not recommend buying, selling or any action (no investment advice).
Use ₹ and Indian number grouping as given. No headings, no bullet points.`

// wireSummary turns on the optional AI paragraph of the weekly report (shared client internal/llm,
// usage logged to ai_usage). The client is built per call, so it follows the active provider (which the
// Configuration page can switch at runtime); without an AI key the summarizer errors and the report
// stays code-only (addSummary ignores the error).
func wireSummary(d *modules.Deps) {
	summarizer = func(ctx context.Context, user uuid.UUID, secs []store.Section) (string, error) {
		c, err := llm.New(d.Pool)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, s := range secs {
			fmt.Fprintf(&b, "%s: %s\n", s.Title, s.Text)
			for _, l := range s.Lines {
				fmt.Fprintf(&b, "  - %s\n", l)
			}
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		r, err := c.Do(ctx, llm.Call{UserID: &user, Purpose: "weekly_summary", Model: llm.ModelFast, System: summarySystem, User: b.String(), MaxTokens: 300})
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(r.Text), nil
	}
}
