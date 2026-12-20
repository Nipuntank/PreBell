package reports

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"prebell/api/internal/agent"
	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
	"prebell/api/internal/llm"
)

func (s *handlers) createReport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Symbol string `json:"symbol"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil || strings.TrimSpace(req.Symbol) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "symbol is required")
		return
	}
	uid := auth.FromContext(r.Context()).ID
	a := s.setupAgent()
	rep, err := a.CreateReport(r.Context(), uid, req.Symbol)
	switch {
	case errors.Is(err, llm.ErrNotConfigured):
		httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": llm.NotConfiguredMessage, "code": "ai_not_configured"})
		return
	case errors.Is(err, agent.ErrUnknownSymbol):
		httpx.WriteError(w, http.StatusNotFound, "unknown symbol")
		return
	case err != nil:
		fail(w, err)
		return
	}
	go func(id int64) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := a.GenerateReport(ctx, uid, id); err != nil {
			slog.Error("report generation", "report", id, "err", err)
		}
	}(rep.ID)
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"report": rep})
}

func (s *handlers) listReports(w http.ResponseWriter, r *http.Request) {
	uid := auth.FromContext(r.Context()).ID
	list, err := s.setupAgent().ListReports(r.Context(), uid)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"reports": list})
}

func (s *handlers) getReport(w http.ResponseWriter, r *http.Request) {
	uid := auth.FromContext(r.Context()).ID
	id, ok := pathID(r)
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "bad id")
		return
	}
	rep, err := s.setupAgent().GetReport(r.Context(), uid, id, true)
	if errors.Is(err, agent.ErrReportNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "report not found")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"report": rep})
}
