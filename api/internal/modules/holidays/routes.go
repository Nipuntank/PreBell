// Package holidays is the market holidays module.
//
// Routes (under /api, signed in):
//
//	GET /holidays?year=   NSE equity holidays of the year + today's market status
//
// No jobs (the calendar is loaded by the Python nse_holidays job). Queries: market.sql (HolidaysBetween).
package holidays

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/market"
	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "holidays", API: Routes})
}

type handlers struct{ *modules.Deps }

func (s *handlers) cal() *market.Calendar { return market.NewCalendar(s.Q, s.Cfg.Location) }

// Routes mounts the holidays endpoint under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/holidays", s.holidays)
}
