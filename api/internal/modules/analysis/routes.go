// Package analysis is the deep-analysis module: look-through exposure, MF overlap, risk, warnings,
// Regular vs Direct cost, SIP tracker, dividends, snapshots, rebalance and the screener (web:
// /analysis, /rebalance, /screener). Every handler scopes by the signed-in user; another user's rows
// are indistinguishable from missing rows (404).
//
// Routes (under /api, signed in):
//
//	GET  /analysis/overview | exposure | overlap | risk | warnings | cost | sips | dividends | snapshots
//	POST /analysis/snapshots/backfill
//	GET  /analysis/settings, PUT /analysis/settings
//	GET  /analysis/rebalance, PUT /analysis/rebalance/targets
//	GET  /screener/fields, POST /screener/run
//	GET  /screener/saved, POST /screener/saved
//	GET | PUT | DELETE /screener/saved/{id}, POST /screener/saved/{id}/run
//
// Jobs (jobs.go): p6_snapshots, p6_screens_notices. The domain code is internal/analysis (+ /store).
// The weekly report is the reports module.
package analysis

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "analysis", API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

// Routes mounts the analysis and screener endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Route("/analysis", func(r chi.Router) {
		r.Get("/overview", s.overview)
		r.Get("/exposure", s.exposure)
		r.Get("/overlap", s.overlap)
		r.Get("/risk", s.risk)
		r.Get("/warnings", s.warnings)
		r.Get("/cost", s.cost)
		r.Get("/sips", s.sips)
		r.Get("/dividends", s.dividends)
		r.Get("/snapshots", s.snapshots)
		r.Post("/snapshots/backfill", s.backfill)
		r.Get("/settings", s.getSettings)
		r.Put("/settings", s.putSettings)
		r.Get("/rebalance", s.rebalance)
		r.Put("/rebalance/targets", s.putTargets)
	})
	r.Route("/screener", func(r chi.Router) {
		r.Get("/fields", s.screenFields)
		r.Post("/run", s.screenRun)
		r.Get("/saved", s.listScreens)
		r.Post("/saved", s.createScreen)
		r.Get("/saved/{id}", s.getScreen)
		r.Put("/saved/{id}", s.updateScreen)
		r.Delete("/saved/{id}", s.deleteScreen)
		r.Post("/saved/{id}/run", s.runSaved)
	})
}
