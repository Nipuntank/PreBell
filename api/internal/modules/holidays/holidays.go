package holidays

import (
	"net/http"
	"strconv"
	"time"

	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
)

type holidayView struct {
	Date        string `json:"date"`
	Weekday     string `json:"weekday"`
	Description string `json:"description"`
	Special     bool   `json:"specialSession"`
	Source      string `json:"source"`
	Past        bool   `json:"past"`
}

func (s *handlers) holidays(w http.ResponseWriter, r *http.Request) {
	now := s.Now()
	year := now.Year()
	if v, err := strconv.Atoi(r.URL.Query().Get("year")); err == nil && v >= 2000 && v <= 2100 {
		year = v
	}
	from := time.Date(year, 1, 1, 0, 0, 0, 0, s.Cfg.Location)
	rows, err := s.Q.HolidaysBetween(r.Context(), db.HolidaysBetweenParams{
		FromDate: httpx.Date(from), ToDate: httpx.Date(from.AddDate(1, 0, -1)),
	})
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	today := now.Format("2006-01-02")
	out := make([]holidayView, 0, len(rows))
	for _, h := range rows {
		d := h.HolidayDate.Time.Format("2006-01-02")
		out = append(out, holidayView{Date: d, Weekday: h.HolidayDate.Time.Weekday().String(),
			Description: h.Description, Special: h.IsSpecialSession, Source: h.Source, Past: d < today})
	}
	st, err := s.cal().Status(r.Context(), time.Now())
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"year": year, "exchange": "NSE", "segment": "equity", "holidays": out, "status": st,
		"published": len(out) > 0,
	})
}
