package metals

import (
	"net/http"
	"strconv"

	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	"prebell/api/internal/modules"
)

var metalLabels = map[string]string{
	"gold_999":   "Gold 24K (999)",
	"gold_995":   "Gold 995",
	"gold_916":   "Gold 22K (916)",
	"silver_999": "Silver 999",
}

var metalOrder = []string{"gold_999", "gold_995", "gold_916", "silver_999"}

type View struct {
	Metal     string           `json:"metal"`
	Label     string           `json:"label"`
	Unit      string           `json:"unit"`
	Rate      decimal.Decimal  `json:"rate"`
	Date      string           `json:"date"`
	Session   string           `json:"session"`
	PrevRate  *decimal.Decimal `json:"prevRate"`
	PrevDate  *string          `json:"prevDate"`
	Change    *decimal.Decimal `json:"change"`
	ChangePct *decimal.Decimal `json:"changePct"`
	AM        *decimal.Decimal `json:"am"`
	PM        *decimal.Decimal `json:"pm"`
}

type Day struct {
	Date string           `json:"date"`
	AM   *decimal.Decimal `json:"am"`
	PM   *decimal.Decimal `json:"pm"`
}

// Summary: latest rate per metal (PM if published, else AM) vs the previous day's closing
// rate (PM, else AM). rows must be ordered by metal, date, session.
func Summary(rows []db.MetalRatesSinceRow) ([]View, map[string][]Day) {
	days := map[string][]Day{}
	units := map[string]string{}
	for _, r := range rows {
		units[r.Metal] = r.Unit
		d := r.RateDate.Time.Format("2006-01-02")
		list := days[r.Metal]
		if len(list) == 0 || list[len(list)-1].Date != d {
			list = append(list, Day{Date: d})
		}
		rate := r.RateInr
		switch r.Session {
		case "am":
			list[len(list)-1].AM = &rate
		case "pm":
			list[len(list)-1].PM = &rate
		}
		days[r.Metal] = list
	}
	closeOf := func(d Day) *decimal.Decimal {
		if d.PM != nil {
			return d.PM
		}
		return d.AM
	}
	var out []View
	for _, m := range metalOrder {
		list := days[m]
		if len(list) == 0 {
			continue
		}
		last := list[len(list)-1]
		v := View{Metal: m, Label: metalLabels[m], Unit: units[m], Date: last.Date, AM: last.AM, PM: last.PM}
		v.Rate = *closeOf(last)
		v.Session = "pm"
		if last.PM == nil {
			v.Session = "am"
		}
		if len(list) > 1 {
			prev := list[len(list)-2]
			pr := *closeOf(prev)
			ch := v.Rate.Sub(pr)
			v.PrevRate, v.PrevDate, v.Change, v.ChangePct = &pr, &prev.Date, &ch, httpx.Pct(v.Rate, pr)
		}
		out = append(out, v)
	}
	return out, days
}

// Rows returns the IBJA rates of the last `days` days (ordered by metal, date, session; Summary needs that order).
func Rows(r *http.Request, d *modules.Deps, days int) ([]db.MetalRatesSinceRow, error) {
	return d.Q.MetalRatesSince(r.Context(), httpx.Date(d.Now().AddDate(0, 0, -days)))
}

func (s *handlers) metals(w http.ResponseWriter, r *http.Request) {
	days := 365
	if v, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && v > 0 && v <= 3650 {
		days = v
	}
	rows, err := Rows(r, s.Deps, days)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	latest, history := Summary(rows)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"latest": latest, "history": history, "labels": metalLabels, "source": "IBJA (ibjarates.com)",
		"note": "IBJA benchmark rates excl. GST and making charges; gold per 10 g, silver per kg.",
	})
}
