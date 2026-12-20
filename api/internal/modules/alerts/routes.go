// Package alerts is the alerts module: the caller's recent alerts, custom alert rules, and the jobs
// that evaluate the rules and send the alert_event outbox to Telegram (the engine in internal/alerts is
// the only code that sends alerts, docs/contracts.md §1).
//
// Routes (under /api, signed in):
//
//	GET    /alerts              recent alert_event rows (+ status / reason)
//	GET    /alerts/rules        the caller's rules (defaults and per-instrument)
//	POST   /alerts/rules        add a per-instrument rule (move %, target price)
//	PATCH  /alerts/rules/{id}
//	DELETE /alerts/rules/{id}
//
// Jobs (jobs.go): alert_eval_live, alert_eval_eod, alert_eval_nav, alert_eval_metals, alert_sender.
// Delivery settings (quiet hours, caps, thresholds, mute) are in the settings module.
// Queries: alerts.sql.
package alerts

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "alerts", API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

// Routes mounts the alerts endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/alerts", s.recentAlerts)
	r.Get("/alerts/rules", s.listRules)
	r.Post("/alerts/rules", s.createRule)
	r.Patch("/alerts/rules/{id}", s.updateRule)
	r.Delete("/alerts/rules/{id}", s.deleteRule)
}
