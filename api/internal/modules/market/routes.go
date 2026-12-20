// Package market is the market module: dashboard, market status, instrument search, the company /
// index page (detail, price history, fundamentals) and the live quote job.
//
// Routes (under /api, signed in):
//
//	GET /dashboard                            indices, movers, 52-week highs/lows, breadth, sectors, FII/DII, global, metals
//	GET /market/status                        open / closed / holiday (NSE calendar)
//	GET /instruments/search?q=                stocks, ETFs, indices and mutual funds
//	GET /instruments/{symbol}                 company / index detail (+ the caller's star)
//	GET /instruments/{symbol}/prices?range=   OHLC history
//	GET /instruments/{symbol}/fundamentals    annual, quarterly, shareholding, corporate actions, valuation (company.go)
//
// Jobs (jobs.go): live_quotes.
//
// Files: dashboard.go (dashboard, status, indices), instruments.go (search, detail, prices, series stats),
// company.go (fundamentals), jobs.go. Queries: internal/db/queries/market.sql.
package market

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "market", API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

// Routes mounts the market endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/dashboard", s.dashboard)
	r.Get("/market/status", s.marketStatus)
	r.Get("/instruments/search", s.search)
	r.Get("/instruments/{symbol}", s.instrument)
	r.Get("/instruments/{symbol}/prices", s.prices)
	r.Get("/instruments/{symbol}/fundamentals", s.fundamentals)
}
