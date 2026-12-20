package market

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"prebell/api/internal/auth"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	"prebell/api/internal/modules/review"
)

type searchResult struct {
	Type       string           `json:"type"` // stock | etf | index | sgb | reit | invit | mf
	ID         *int64           `json:"id,omitempty"`
	Symbol     *string          `json:"symbol,omitempty"`
	SchemeCode *int32           `json:"schemeCode,omitempty"`
	Name       string           `json:"name"`
	Detail     *string          `json:"detail,omitempty"` // sector / AMC · category
	Nav        *decimal.Decimal `json:"nav,omitempty"`
	Score      float64          `json:"score"`
}

func (s *handlers) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 60 {
		q = q[:60]
	}
	limit := 10
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 50 {
		limit = v
	}
	out := []searchResult{}
	if q == "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"q": q, "results": out})
		return
	}
	typ := r.URL.Query().Get("type") // "", "instrument", "mf"
	ctx := r.Context()
	if typ != "mf" {
		rows, err := s.Q.SearchInstruments(ctx, db.SearchInstrumentsParams{Q: q, Lim: int32(limit)})
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		for _, x := range rows {
			id := x.ID
			out = append(out, searchResult{Type: x.Kind, ID: &id, Symbol: x.NseSymbol, Name: x.Name, Detail: x.Sector, Score: x.Score})
		}
	}
	if typ != "instrument" && len(q) >= 2 {
		rows, err := s.Q.SearchSchemes(ctx, db.SearchSchemesParams{Q: q, Lim: int32(limit)})
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		for _, x := range rows {
			code := x.SchemeCode
			detail := strings.TrimSpace(strings.Join(nonEmpty(x.Amc, x.Category), " · "))
			out = append(out, searchResult{Type: "mf", SchemeCode: &code, Name: x.Name, Detail: &detail,
				Nav: httpx.Dec(x.LatestNav), Score: x.Score})
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"q": q, "results": out})
}

func nonEmpty(ss ...*string) []string {
	var out []string
	for _, s := range ss {
		if s != nil && *s != "" {
			out = append(out, *s)
		}
	}
	return out
}

// RangeStart maps 1M/3M/6M/1Y/3Y/5Y/MAX to a start date.
func RangeStart(rng string, now time.Time) (time.Time, string) {
	switch strings.ToUpper(rng) {
	case "1M":
		return now.AddDate(0, -1, 0), "1M"
	case "3M":
		return now.AddDate(0, -3, 0), "3M"
	case "6M":
		return now.AddDate(0, -6, 0), "6M"
	case "3Y":
		return now.AddDate(-3, 0, 0), "3Y"
	case "5Y":
		return now.AddDate(-5, 0, 0), "5Y"
	case "MAX":
		return time.Date(1990, 1, 1, 0, 0, 0, 0, now.Location()), "MAX"
	default:
		return now.AddDate(-1, 0, 0), "1Y"
	}
}

type Point struct {
	Time   string   `json:"time"`
	Open   *float64 `json:"open,omitempty"`
	High   *float64 `json:"high,omitempty"`
	Low    *float64 `json:"low,omitempty"`
	Close  float64  `json:"close"`
	Volume *int64   `json:"volume,omitempty"`
}

func f64(d decimal.NullDecimal) *float64 {
	if !d.Valid {
		return nil
	}
	f, _ := d.Decimal.Float64()
	return &f
}

func (s *handlers) loadInstrument(w http.ResponseWriter, r *http.Request) (db.Instrument, bool) {
	sym := strings.ToUpper(strings.TrimSpace(chi.URLParam(r, "symbol")))
	in, err := s.Q.GetInstrumentBySymbol(r.Context(), sym)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "instrument not found")
		return in, false
	}
	if err != nil {
		httpx.Fail(w, err)
		return in, false
	}
	return in, true
}

func (s *handlers) history(r *http.Request, in db.Instrument, since time.Time) ([]Point, error) {
	pts := []Point{}
	if in.Kind == "index" && in.IndexCode != nil {
		rows, err := s.Q.IndexHistory(r.Context(), db.IndexHistoryParams{IndexCode: *in.IndexCode, Since: httpx.Date(since)})
		if err != nil {
			return nil, err
		}
		for _, x := range rows {
			c, _ := x.Close.Float64()
			pts = append(pts, Point{Time: x.TradeDate.Time.Format("2006-01-02"), Open: f64(x.Open), High: f64(x.High), Low: f64(x.Low), Close: c})
		}
		return pts, nil
	}
	rows, err := s.Q.PriceHistory(r.Context(), db.PriceHistoryParams{InstrumentID: in.ID, Since: httpx.Date(since)})
	if err != nil {
		return nil, err
	}
	for _, x := range rows {
		c, _ := x.Close.Float64()
		pts = append(pts, Point{Time: x.TradeDate.Time.Format("2006-01-02"), Open: f64(x.Open), High: f64(x.High),
			Low: f64(x.Low), Close: c, Volume: x.Volume})
	}
	return pts, nil
}

func (s *handlers) prices(w http.ResponseWriter, r *http.Request) {
	in, ok := s.loadInstrument(w, r)
	if !ok {
		return
	}
	since, rng := RangeStart(r.URL.Query().Get("range"), s.Now())
	pts, err := s.history(r, in, since)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"symbol": in.NseSymbol, "range": rng, "points": pts})
}

// Stats summarises a close series (used for indices, which have no instrument_stat row).
type Stats struct {
	High52w   *float64 `json:"high52w"`
	Low52w    *float64 `json:"low52w"`
	Return1m  *float64 `json:"return1m"`
	Return1y  *float64 `json:"return1y"`
	LastClose *float64 `json:"lastClose"`
	PrevClose *float64 `json:"prevClose"`
}

func SeriesStats(pts []Point) Stats {
	var st Stats
	if len(pts) == 0 {
		return st
	}
	last := pts[len(pts)-1]
	lastT, _ := time.Parse("2006-01-02", last.Time)
	lc := last.Close
	st.LastClose = &lc
	if len(pts) > 1 {
		pc := pts[len(pts)-2].Close
		st.PrevClose = &pc
	}
	var hi, lo float64
	first := true
	retAt := func(days int) *float64 {
		cut := lastT.AddDate(0, 0, -days)
		var base *float64
		for i := range pts {
			t, _ := time.Parse("2006-01-02", pts[i].Time)
			if t.After(cut) {
				break
			}
			c := pts[i].Close
			base = &c
		}
		if base == nil || *base == 0 {
			return nil
		}
		v := (lc/(*base) - 1) * 100
		return &v
	}
	for _, p := range pts {
		t, _ := time.Parse("2006-01-02", p.Time)
		if !t.After(lastT.AddDate(-1, 0, 0)) {
			continue
		}
		h, l := p.Close, p.Close
		if p.High != nil {
			h = *p.High
		}
		if p.Low != nil {
			l = *p.Low
		}
		if first || h > hi {
			hi = h
		}
		if first || l < lo {
			lo = l
		}
		first = false
	}
	if !first {
		st.High52w, st.Low52w = &hi, &lo
	}
	st.Return1m, st.Return1y = retAt(30), retAt(365)
	return st
}

func (s *handlers) instrument(w http.ResponseWriter, r *http.Request) {
	in, ok := s.loadInstrument(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	resp := map[string]any{
		"instrument": map[string]any{
			"id": in.ID, "symbol": in.NseSymbol, "name": in.Name, "kind": in.Kind, "isin": in.Isin,
			"series": in.Series, "sector": in.Sector, "industry": in.Industry, "mcapBucket": in.McapBucket,
			"isNifty500": in.IsNifty500, "indexCode": in.IndexCode,
		},
	}
	if st, err := s.Q.GetInstrumentStat(ctx, in.ID); err == nil {
		resp["stats"] = st
	} else if !errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(w, err)
		return
	}
	if in.Kind == "index" {
		pts, err := s.history(r, in, s.Now().AddDate(-1, 0, -10))
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		resp["indexStats"] = SeriesStats(pts)
	}
	// Last EOD bar for the day range
	if bars, err := s.history(r, in, s.Now().AddDate(0, 0, -10)); err == nil && len(bars) > 0 {
		resp["lastBar"] = bars[len(bars)-1]
	}
	if q, err := s.Q.GetQuoteLatest(ctx, in.ID); err == nil {
		resp["quote"] = q
	} else if !errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(w, err)
		return
	}
	if in.Kind != "index" {
		star, err := s.Q.GetStarForInstrument(ctx, db.GetStarForInstrumentParams{UserID: auth.FromContext(ctx).ID, InstrumentID: &in.ID})
		if err == nil {
			resp["star"] = review.StarOut(star)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			httpx.Fail(w, err)
			return
		}
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}
