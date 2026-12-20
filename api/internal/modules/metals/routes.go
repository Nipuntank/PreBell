// Package metals is the gold & silver module (IBJA benchmark rates).
//
// Routes (under /api, signed in):
//
//	GET /metals?days=365   latest rate per metal vs the previous day + daily AM/PM history
//
// Summary and Rows are also used by the market dashboard. No jobs (the rates are fetched by the
// Python ibja job; metal alerts are evaluated by the alerts module). Queries: market.sql (MetalRatesSince).
package metals

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "metals", API: Routes})
}

type handlers struct{ *modules.Deps }

// Routes mounts the metals endpoint under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/metals", s.metals)
}
