// Package httpapi is the server shell: global middleware, CORS, /healthz, and the /api group behind
// auth.Middleware. Every endpoint comes from a feature module in internal/modules (each one registers
// itself; internal/modules/all links them all in). Shared helpers are in internal/httpx.
package httpapi

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"prebell/api/internal/httpx"
	"prebell/api/internal/modules"
	_ "prebell/api/internal/modules/all" // registers every module
)

type Server struct {
	Deps *modules.Deps
}

func (s *Server) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP, middleware.Recoverer, middleware.Timeout(120*time.Second))
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   s.Deps.Cfg.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Content-Type"},
		AllowCredentials: true, // the access_token cookie; origins are explicit (config refuses "*")
		MaxAge:           300,
	}))

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Public module routes outside /api auth (/auth/*, POST /cron/tick, POST /telegram/webhook); each guards itself.
	modules.MountPublic(r, s.Deps)

	r.Route("/api", func(r chi.Router) {
		r.Use(s.Deps.Auth.Middleware)
		modules.MountAPI(r, s.Deps)
	})
	return r
}
