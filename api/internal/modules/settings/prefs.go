package settings

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"

	"prebell/api/internal/auth"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
)

type prefs struct {
	Premarket *bool `json:"premarket"`
	NewsPicks *bool `json:"newsPicks"`
}

func (s *handlers) getPrefs(w http.ResponseWriter, r *http.Request) {
	u := auth.FromContext(r.Context())
	p, err := s.Q.GetPrefs(r.Context(), u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		p, err = db.GetPrefsRow{Premarket: true, NewsPicks: true}, nil // defaults: on
	}
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, p)
}

func (s *handlers) putPrefs(w http.ResponseWriter, r *http.Request) {
	u := auth.FromContext(r.Context())
	var in prefs
	if err := httpx.ReadJSON(r, &in); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad JSON")
		return
	}
	cur, err := s.Q.GetPrefs(r.Context(), u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		cur, err = db.GetPrefsRow{Premarket: true, NewsPicks: true}, nil
	}
	if err != nil {
		fail(w, err)
		return
	}
	if in.Premarket != nil {
		cur.Premarket = *in.Premarket
	}
	if in.NewsPicks != nil {
		cur.NewsPicks = *in.NewsPicks
	}
	out, err := s.Q.SetPrefs(r.Context(), db.SetPrefsParams{UserID: u.ID, Premarket: cur.Premarket, NewsPicks: cur.NewsPicks})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func fail(w http.ResponseWriter, err error) {
	slog.Error("phase7 api", "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "db error")
}
