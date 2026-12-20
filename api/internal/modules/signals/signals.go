package signals

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"prebell/api/internal/agent"
	"prebell/api/internal/httpx"
)

func (s *handlers) trackRecord(w http.ResponseWriter, r *http.Request) {
	tr, err := agent.TrackRecord(r.Context(), s.Pool, 0)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, tr)
}

func (s *handlers) instrument(w http.ResponseWriter, r *http.Request) *agent.Instrument {
	in, err := agent.ResolveSymbol(r.Context(), s.Pool, chi.URLParam(r, "symbol"))
	if errors.Is(err, agent.ErrUnknownSymbol) {
		httpx.WriteError(w, http.StatusNotFound, "unknown symbol")
		return nil
	}
	if err != nil {
		fail(w, err)
		return nil
	}
	return in
}

func (s *handlers) signal(w http.ResponseWriter, r *http.Request) {
	in := s.instrument(w, r)
	if in == nil {
		return
	}
	d, err := agent.LoadSignalDetail(r.Context(), s.Pool, in)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, d)
}

func (s *handlers) signalHistory(w http.ResponseWriter, r *http.Request) {
	in := s.instrument(w, r)
	if in == nil {
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 3650 {
		days = 365
	}
	h, err := agent.SignalHistory(r.Context(), s.Pool, in.ID, days)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"symbol": in.Symbol, "history": h})
}
