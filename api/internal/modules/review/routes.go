// Package review is the review list module (stars: stocks, ETFs and funds the user follows, with an
// optional target price and note) plus the agent's review of that list. The web URL is /starred.
//
// Routes (under /api, signed in):
//
//	GET    /stars        the caller's stars with live/EOD price and distance to target
//	POST   /stars        add (symbol, instrument id or scheme code)
//	PATCH  /stars/{id}   change target / note
//	DELETE /stars/{id}
//	GET    /review       agent review of the starred and held stocks (signals, news, events)
//
// StarOut is also used by the market and mutualfunds pages. No jobs. Queries: review.sql.
package review

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"prebell/api/internal/httpx"
	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "review", API: Routes})
}

type handlers struct{ *modules.Deps }

// Routes mounts the review list endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/stars", s.listStars)
	r.Post("/stars", s.createStar)
	r.Patch("/stars/{id}", s.updateStar)
	r.Delete("/stars/{id}", s.deleteStar)
	r.Get("/review", s.review)
}

func fail(w http.ResponseWriter, err error) {
	slog.Error("phase5 api", "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "server error")
}
