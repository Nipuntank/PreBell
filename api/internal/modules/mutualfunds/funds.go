package mutualfunds

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/auth"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	"prebell/api/internal/modules/market"
	"prebell/api/internal/modules/review"
)

func (s *handlers) loadScheme(w http.ResponseWriter, r *http.Request) (db.MfScheme, bool) {
	code, err := strconv.Atoi(chi.URLParam(r, "code"))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad scheme code")
		return db.MfScheme{}, false
	}
	m, err := s.Q.GetMfScheme(r.Context(), int32(code))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "scheme not found")
		return m, false
	}
	if err != nil {
		httpx.Fail(w, err)
		return m, false
	}
	return m, true
}

func (s *handlers) fund(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadScheme(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	resp := map[string]any{"scheme": m, "historyTracked": false}
	navs, err := s.Q.MfNavHistory(ctx, db.MfNavHistoryParams{SchemeCode: m.SchemeCode, Since: httpx.Date(s.Now().AddDate(-1, 0, -10))})
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	if len(navs) > 0 {
		pts := make([]market.Point, len(navs))
		for i, n := range navs {
			c, _ := n.Nav.Float64()
			pts[i] = market.Point{Time: n.NavDate.Time.Format("2006-01-02"), Close: c}
		}
		resp["historyTracked"] = true
		resp["navStats"] = market.SeriesStats(pts)
	}
	star, err := s.Q.GetStarForScheme(ctx, db.GetStarForSchemeParams{UserID: auth.FromContext(ctx).ID, SchemeCode: &m.SchemeCode})
	if err == nil {
		resp["star"] = review.StarOut(star)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *handlers) fundNavs(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadScheme(w, r)
	if !ok {
		return
	}
	since, rng := market.RangeStart(r.URL.Query().Get("range"), s.Now())
	navs, err := s.Q.MfNavHistory(r.Context(), db.MfNavHistoryParams{SchemeCode: m.SchemeCode, Since: httpx.Date(since)})
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	pts := make([]market.Point, 0, len(navs))
	for _, n := range navs {
		c, _ := n.Nav.Float64()
		pts = append(pts, market.Point{Time: n.NavDate.Time.Format("2006-01-02"), Close: c})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"schemeCode": m.SchemeCode, "range": rng, "points": pts,
		"note": "NAV history is kept only for starred or held funds (backfilled by the nightly amfi_nav job)."})
}
