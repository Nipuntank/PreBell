package signals

import (
	"context"
	"errors"
	"fmt"
	"time"

	"prebell/api/internal/agent"
	"prebell/api/internal/cron"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/llm"
	"prebell/api/internal/modules"
)

// Jobs builds the agent (sets the process-wide responder used by chat.Default) and returns:
//   - signal_explain: AI 3-line explanation for today's signals of starred/held stocks (fast model),
//     20:45 and 21:30 on trading days in case the Python job finishes late. Skips cleanly without an AI key.
func Jobs(d *modules.Deps) []cron.Job {
	agent.Setup(d.Pool, d.Cfg.Location)
	return []cron.Job{{
		Name: "signal_explain",
		Due: cron.OnTradingDays(d.Cal, func(ctx context.Context, now time.Time) (bool, error) {
			a, _ := cron.DailyAt(20, 45)(ctx, now)
			b, _ := cron.DailyAt(21, 30)(ctx, now)
			return a || b, nil
		}),
		Timeout: 4 * time.Minute,
		Run: func(ctx context.Context) (int, any, error) {
			// per run, not at startup: the AI provider may be switched at runtime (Configuration page)
			n, err := agent.Setup(d.Pool, d.Cfg.Location).ExplainSignals(ctx, 200)
			if errors.Is(err, llm.ErrNotConfigured) {
				return 0, map[string]string{"skipped": "AI not configured"}, nil
			}
			if errors.Is(err, llm.ErrDailyCap) || errors.Is(err, llm.ErrQuotaExhausted) || errors.Is(err, llm.ErrRateLimited) {
				return n, map[string]int{"explained": n}, jobrun.Skip(fmt.Sprintf("signal explanations paused after %d: %s", n, llm.UserMessage(err)))
			}
			return n, map[string]int{"explained": n}, err
		},
	}}
}
