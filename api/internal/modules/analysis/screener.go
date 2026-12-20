package analysis

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"prebell/api/internal/analysis"
	"prebell/api/internal/analysis/store"
	"prebell/api/internal/httpx"
)

const screenerDisclaimer = "Screener results only show which stocks match your rules. They are not buy or sell advice."

func (s *handlers) screenFields(w http.ResponseWriter, r *http.Request) {
	st := s.newStore()
	cov, err := st.Coverage(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	var sectors []string
	rows, err := s.Pool.Query(r.Context(), `select distinct sector from instrument where kind = 'stock' and is_active and sector is not null order by 1`)
	if err != nil {
		fail(w, err)
		return
	}
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err == nil {
			sectors = append(sectors, x)
		}
	}
	rows.Close()
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"fields": analysis.ScreenFields, "sectors": sectors, "coverage": cov,
		"disclaimer": screenerDisclaimer, "hasValuation": st.Caps(r.Context()).HasValuation})
}

func (s *handlers) screenRun(w http.ResponseWriter, r *http.Request) {
	var req analysis.ScreenRequest
	if err := httpx.ReadJSON(r, &req); err != nil {
		badRequest(w, "invalid JSON body")
		return
	}
	res, err := s.newStore().RunScreen(r.Context(), req)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"rows": res.Rows, "total": res.Total, "disclaimer": screenerDisclaimer})
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	return id, err == nil && id > 0
}

func notFound(w http.ResponseWriter) {
	httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not found", "code": "not_found"})
}

func (s *handlers) listScreens(w http.ResponseWriter, r *http.Request) {
	out, err := s.newStore().ListScreens(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"screens": out})
}

type screenBody struct {
	Name          string                  `json:"name"`
	Filters       []analysis.ScreenFilter `json:"filters"`
	Universe      string                  `json:"universe"`
	Sort          string                  `json:"sort"`
	AlertsEnabled bool                    `json:"alertsEnabled"`
}

func (b screenBody) saved() store.SavedScreen {
	return store.SavedScreen{Name: b.Name, Filters: b.Filters, Universe: b.Universe, Sort: b.Sort, AlertsEnabled: b.AlertsEnabled}
}

func (s *handlers) createScreen(w http.ResponseWriter, r *http.Request) {
	var b screenBody
	if err := httpx.ReadJSON(r, &b); err != nil {
		badRequest(w, "invalid JSON body")
		return
	}
	sc, err := s.newStore().CreateScreen(r.Context(), httpx.UserID(r), b.saved())
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, sc)
}

func (s *handlers) getScreen(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		notFound(w)
		return
	}
	sc, err := s.newStore().GetScreen(r.Context(), httpx.UserID(r), id)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sc)
}

func (s *handlers) updateScreen(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		notFound(w)
		return
	}
	var b screenBody
	if err := httpx.ReadJSON(r, &b); err != nil {
		badRequest(w, "invalid JSON body")
		return
	}
	sc, err := s.newStore().UpdateScreen(r.Context(), httpx.UserID(r), id, b.saved())
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sc)
}

func (s *handlers) deleteScreen(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		notFound(w)
		return
	}
	done, err := s.newStore().DeleteScreen(r.Context(), httpx.UserID(r), id)
	if err != nil {
		fail(w, err)
		return
	}
	if !done {
		notFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *handlers) runSaved(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		notFound(w)
		return
	}
	st := s.newStore()
	sc, err := st.GetScreen(r.Context(), httpx.UserID(r), id)
	if err != nil {
		fail(w, err)
		return
	}
	res, err := st.RunScreen(r.Context(), analysis.ScreenRequest{Filters: sc.Filters, Universe: sc.Universe, Sort: sc.Sort, Limit: 200})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"screen": sc, "rows": res.Rows, "total": res.Total, "disclaimer": screenerDisclaimer})
}
