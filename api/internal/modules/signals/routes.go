// Package signals is the signals module: the per-stock signal card on the company page and the
// signals' track record. The signals themselves are computed by the Python analytics_nightly job
// (~20:00 IST), which also queues signal_change alerts and brief items.
//
// Routes (under /api, signed in):
//
//	GET /signals/track-record          hit rate of past signals
//	GET /signals/{symbol}              today's signal (+ the AI explanation when there is one)
//	GET /signals/{symbol}/history
//
// Jobs (jobs.go): signal_explain. The agent is internal/agent.
package signals

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"prebell/api/internal/httpx"
	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "signals", API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

// Routes mounts the signals endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/signals/track-record", s.trackRecord)
	r.Get("/signals/{symbol}", s.signal)
	r.Get("/signals/{symbol}/history", s.signalHistory)
}

func fail(w http.ResponseWriter, err error) {
	slog.Error("phase5 api", "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "server error")
}
