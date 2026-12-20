package market

import (
	"context"
	"os"
	"time"

	"prebell/api/internal/cron"
	"prebell/api/internal/evening"
	"prebell/api/internal/importrun"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/market/angel"
	"prebell/api/internal/modules"
	"prebell/api/internal/quotes"
)

// Jobs:
//   - live_quotes: every tick during market hours → quote_latest + quote_intraday (Angel One).
//     Records status 'skipped' while Angel One keys are not configured.
//   - evening_chain: Mon–Fri from 19:30 IST, in the background — the Python EOD chain (bhavcopy, indices,
//     analytics, FII/DII, AMFI NAV) for every day not loaded yet; retries until NSE / AMFI publish
//     (internal/evening). On by default only in a local env (production runs the GitHub workflows);
//     EVENING_CHAIN=on / off overrides.
func Jobs(d *modules.Deps) []cron.Job {
	acfg := angel.ConfigFromEnv()
	var client angel.QuoteClient
	if acfg.Enabled() {
		client = angel.New(acfg)
	}
	chain := &evening.Chain{
		Store: evening.PGStore{Pool: d.Pool, Loc: d.Cfg.Location}, Cal: d.Cal,
		Runner: evening.Exec{Dir: importrun.JobsDir()}, Loc: d.Cfg.Location,
	}
	switch os.Getenv("EVENING_CHAIN") {
	case "on":
	case "off":
		chain.Off = true
	default:
		chain.Off = !d.Cfg.IsLocal()
	}
	return []cron.Job{{
		Name:    evening.JobName,
		Due:     chain.Due,
		Run:     chain.Run,
		Async:   true,
		Timeout: 90 * time.Minute,
	}, {
		Name:    "live_quotes",
		Due:     cron.DuringMarketHours(d.Cal),
		Timeout: 90 * time.Second,
		Run: func(ctx context.Context) (int, any, error) {
			if client == nil {
				return 0, nil, jobrun.Skip("Angel One keys not configured (ANGEL_API_KEY, ANGEL_CLIENT_CODE, ANGEL_PIN, ANGEL_TOTP_SECRET)")
			}
			return quotes.Refresh(ctx, d.Q, client, time.Now().In(d.Cfg.Location))
		},
	}}
}
