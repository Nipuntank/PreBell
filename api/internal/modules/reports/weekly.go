package reports

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"prebell/api/internal/analysis/store"
	"prebell/api/internal/httpx"
)

func (s *handlers) listWeekly(w http.ResponseWriter, r *http.Request) {
	items, err := s.newStore().ListWeekly(r.Context(), httpx.UserID(r))
	if err != nil {
		failWeekly(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"reports": items})
}

func (s *handlers) getWeekly(w http.ResponseWriter, r *http.Request) {
	d, err := time.Parse("2006-01-02", chi.URLParam(r, "date"))
	if err != nil {
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not found", "code": "not_found"})
		return
	}
	items, ok, err := s.newStore().GetWeekly(r.Context(), httpx.UserID(r), d)
	if err != nil {
		failWeekly(w, err)
		return
	}
	if !ok {
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not found", "code": "not_found"})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"date": d.Format("2006-01-02"), "items": items})
}

// generateWeekly builds (or rebuilds) this week's report for the signed-in user now. The report is
// dated the most recent Sunday (today when it is Sunday), like the scheduled job.
func (s *handlers) generateWeekly(w http.ResponseWriter, r *http.Request) {
	st := s.newStore()
	date := reportDate(st.Today())
	secs, err := st.BuildWeekly(r.Context(), httpx.UserID(r), date)
	if err != nil {
		failWeekly(w, err)
		return
	}
	secs = addSummary(r.Context(), httpx.UserID(r), secs)
	if err := st.SaveWeekly(r.Context(), httpx.UserID(r), date, secs); err != nil {
		failWeekly(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"date": date.Format("2006-01-02"), "sections": secs})
}

// reportDate is the Sunday on or before t.
func reportDate(t time.Time) time.Time {
	return t.AddDate(0, 0, -int(t.Weekday()))
}

// summarizer, when set (wireSummary in jobs.go), returns a short paragraph summarising the week's
// sections; it errors without an AI key. Nil = skipped (no AI key needed for the weekly report).
var summarizer func(ctx context.Context, user uuid.UUID, secs []store.Section) (string, error)

// addSummary prepends the AI paragraph when a summarizer is configured; failures are ignored.
func addSummary(ctx context.Context, user uuid.UUID, secs []store.Section) []store.Section {
	if summarizer == nil {
		return secs
	}
	text, err := summarizer(ctx, user, secs)
	if err != nil || text == "" {
		return secs
	}
	return append([]store.Section{{Section: "portfolio", Priority: 0, Title: "Summary", Text: text, Lines: []string{}}}, secs...)
}
