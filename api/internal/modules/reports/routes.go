// Package reports is the reports module: "Should I invest?" reports (built by the agent in the
// background) and the weekly portfolio report (web: /reports, /reports/:id, /weekly-report).
//
// Routes (under /api, signed in):
//
//	POST /reports                    queue a report for a symbol
//	GET  /reports                    the caller's reports
//	GET  /reports/{id}               one report (another user's id → 404)
//	GET  /weekly-reports/            dates of the caller's weekly reports
//	POST /weekly-reports/generate    build this week's report now
//	GET  /weekly-reports/{date}      one weekly report
//
// Jobs (jobs.go): report_cleanup, p6_weekly_report. The weekly content is built by
// internal/analysis/store (BuildWeekly); the optional AI summary paragraph is wired in jobs.go.
package reports

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/agent"
	"prebell/api/internal/analysis/store"
	"prebell/api/internal/httpx"
	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "reports", API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

func (s *handlers) setupAgent() *agent.Agent { return agent.Setup(s.Pool, s.Cfg.Location) }

func (s *handlers) newStore() *store.Store { return store.New(s.Pool, s.Q, s.Cfg.Location) }

// Routes mounts the reports endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Post("/reports", s.createReport)
	r.Get("/reports", s.listReports)
	r.Get("/reports/{id}", s.getReport)
	r.Route("/weekly-reports", func(r chi.Router) {
		r.Get("/", s.listWeekly)
		r.Post("/generate", s.generateWeekly)
		r.Get("/{date}", s.getWeekly)
	})
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	return id, err == nil && id > 0
}

func fail(w http.ResponseWriter, err error) {
	slog.Error("phase5 api", "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "server error")
}

// failWeekly maps the analysis store's errors (same mapping as the analysis module).
func failWeekly(w http.ResponseWriter, err error) {
	var bad *store.BadInput
	switch {
	case errors.As(err, &bad):
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": bad.Msg, "code": "bad_request"})
	case errors.Is(err, store.ErrDuplicateName):
		httpx.WriteJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "duplicate"})
	case errors.Is(err, pgx.ErrNoRows):
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not found", "code": "not_found"})
	default:
		slog.Error("phase6", "err", err)
		httpx.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal error", "code": "internal"})
	}
}
