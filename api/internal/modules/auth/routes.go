// Package auth is the sign-in module. The session logic lives in internal/auth (docs/auth.md); this
// module mounts it and serves the signed-in user's profile.
//
// Routes:
//
//	/auth/*   public (outside /api): sign-up (request code, complete), login, refresh, logout,
//	          password forgot / reset, authenticate (boot check). Cookie based; see internal/auth.
//	GET /api/me   the signed-in user + profile
//
// No jobs. Queries: auth.sql.
package auth

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "auth", Public: PublicRoutes, API: Routes})
}

type handlers struct{ *modules.Deps }

// PublicRoutes mounts the /auth endpoints (sign-in, sign-up, reset, boot check, logout).
func PublicRoutes(r chi.Router, d *modules.Deps) { d.Auth.Mount(r) }

// Routes mounts GET /api/me.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/me", s.me)
}

func (s *handlers) me(w http.ResponseWriter, r *http.Request) {
	u := auth.FromContext(r.Context())
	p, err := s.Q.GetProfile(r.Context(), u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "profile not found")
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "db error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": u.ID, "email": u.Email, "displayName": u.DisplayName, "profile": p})
}
