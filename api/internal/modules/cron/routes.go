// Package cron is the scheduler module: the /cron/tick entry point, the job heartbeat the web shows,
// and the ops jobs (heartbeat, job_failure_notifier). The dispatcher itself is internal/cron; the
// order jobs run in on a tick is modules.TickOrder.
//
// Routes:
//
//	POST /cron/tick              public (outside /api); X-Cron-Secret header locally, Cloud Scheduler in prod.
//	                             Runs every due job and answers {at, ran, errors}.
//	GET  /api/system/heartbeat   latest job_run per job (signed in)
//
// Jobs (jobs.go): heartbeat, job_failure_notifier.
package cron

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"prebell/api/internal/httpx"
	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "cron", Public: PublicRoutes, API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

// PublicRoutes mounts POST /cron/tick (guarded by the cron secret).
func PublicRoutes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	// Scheduler entry point. Local: X-Cron-Secret header. Prod: Cloud Scheduler OIDC (added at deploy time).
	r.Post("/cron/tick", s.tick)
}

// Routes mounts GET /api/system/heartbeat.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/system/heartbeat", s.heartbeat)
}

func (s *handlers) tick(w http.ResponseWriter, r *http.Request) {
	if !httpx.CronAuthorized(r, s.Cfg.CronSecret) {
		httpx.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s.Cron.Tick(r.Context(), time.Now()))
}

func (s *handlers) heartbeat(w http.ResponseWriter, r *http.Request) {
	runs, err := s.Q.LatestJobRuns(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "db error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"jobs": runs})
}
