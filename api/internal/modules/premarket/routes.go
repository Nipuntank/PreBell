// Package premarket is the pre-market outlook module (the dashboard's pre-market card).
//
// Routes (under /api, signed in):
//
//	GET /premarket/today   latest outlook + the caller's own portfolio paragraph (never another user's)
//
// Jobs (jobs.go): premarket_outlook. Delivery preferences (/notifications/ai-prefs) are in the
// settings module; the domain code is internal/premarket.
package premarket

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "premarket", API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

// Routes mounts the pre-market endpoint under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/premarket/today", s.premarketToday)
}
