package market

import (
	"net/http"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	"prebell/api/internal/market"
	"prebell/api/internal/modules/metals"
)

func (s *handlers) cal() *market.Calendar { return market.NewCalendar(s.Q, s.Cfg.Location) }

type indexView struct {
	Code      string           `json:"code"`
	Symbol    string           `json:"symbol"`
	Name      string           `json:"name"`
	Value     *decimal.Decimal `json:"value"`
	Change    *decimal.Decimal `json:"change"`
	ChangePct *decimal.Decimal `json:"changePct"`
	AsOf      *string          `json:"asOf"`
	Source    string           `json:"source"` // live | eod | none
}

type closeRow struct {
	Date      time.Time
	Close     decimal.Decimal
	ChangePct decimal.NullDecimal
}

// pickIndex prefers a live quote from today (IST) over the last EOD close; EOD day change uses the
// previous close in index_value (or the stored change % when only one close is known).
func pickIndex(closes []closeRow, q *db.QuoteLatest, today time.Time, loc *time.Location) (v indexView) {
	v.Source = "none"
	if q != nil && q.QuotedAt.Valid {
		qt := q.QuotedAt.Time.In(loc)
		if qt.Format("2006-01-02") == today.Format("2006-01-02") &&
			(len(closes) == 0 || qt.Format("2006-01-02") > closes[0].Date.Format("2006-01-02")) {
			ltp := q.Ltp
			v.Value, v.Change, v.ChangePct, v.Source = &ltp, httpx.Dec(q.ChangeAbs), httpx.Dec(q.ChangePct), "live"
			if v.Change == nil && q.PrevClose.Valid {
				c := ltp.Sub(q.PrevClose.Decimal)
				v.Change, v.ChangePct = &c, httpx.Pct(ltp, q.PrevClose.Decimal)
			}
			at := qt.Format(time.RFC3339)
			v.AsOf = &at
			return v
		}
	}
	if len(closes) == 0 {
		return v
	}
	c := closes[0].Close
	d := closes[0].Date.Format("2006-01-02")
	v.Value, v.AsOf, v.Source = &c, &d, "eod"
	if len(closes) > 1 {
		ch := c.Sub(closes[1].Close)
		v.Change, v.ChangePct = &ch, httpx.Pct(c, closes[1].Close)
	} else if closes[0].ChangePct.Valid {
		pct := closes[0].ChangePct.Decimal
		prev := c.Div(decimal.NewFromInt(1).Add(pct.Div(decimal.NewFromInt(100))))
		ch := c.Sub(prev).Round(2)
		v.Change, v.ChangePct = &ch, &pct
	}
	return v
}

func (s *handlers) indices(r *http.Request) ([]indexView, error) {
	ctx := r.Context()
	now := s.Now()
	insts, err := s.Q.IndexInstruments(ctx)
	if err != nil {
		return nil, err
	}
	vals, err := s.Q.RecentIndexValues(ctx, httpx.Date(now.AddDate(0, 0, -30)))
	if err != nil {
		return nil, err
	}
	byCode := map[string][]closeRow{}
	for _, v := range vals {
		byCode[v.IndexCode] = append(byCode[v.IndexCode], closeRow{v.TradeDate.Time, v.Close, v.ChangePct})
	}
	ids := make([]int64, len(insts))
	for i, in := range insts {
		ids[i] = in.ID
	}
	qs, err := s.Q.QuotesForInstruments(ctx, ids)
	if err != nil {
		return nil, err
	}
	qByID := map[int64]*db.QuoteLatest{}
	for i := range qs {
		qByID[qs[i].InstrumentID] = &qs[i]
	}
	out := make([]indexView, 0, len(insts))
	for _, in := range insts {
		v := pickIndex(byCode[in.IndexCode], qByID[in.ID], now, s.Cfg.Location)
		v.Code, v.Symbol, v.Name = in.IndexCode, in.NseSymbol, in.Name
		out = append(out, v)
	}
	return out, nil
}

func (s *handlers) marketStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.cal().Status(r.Context(), time.Now())
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

type mover struct {
	Symbol    *string          `json:"symbol"`
	Name      string           `json:"name"`
	Close     decimal.Decimal  `json:"close"`
	ChangePct *decimal.Decimal `json:"changePct"`
	High52w   *decimal.Decimal `json:"high52w,omitempty"`
	Low52w    *decimal.Decimal `json:"low52w,omitempty"`
}

var globalLabels = map[string]string{
	"^DJI": "Dow Jones", "^IXIC": "Nasdaq", "CL=F": "Crude oil (WTI, $)", "INR=X": "USD/INR", "^TNX": "US 10Y yield (%)",
}

var globalOrder = []string{"^DJI", "^IXIC", "CL=F", "INR=X", "^TNX"}

func (s *handlers) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	indices, err := s.indices(r)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	status, err := s.cal().Status(ctx, time.Now())
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	metalRows, err := metals.Rows(r, s.Deps, 30)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	metalViews, _ := metals.Summary(metalRows)

	resp := map[string]any{"indices": indices, "marketStatus": status, "metals": metalViews}

	statDate, err := s.Q.LatestStatDate(ctx)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	resp["tradeDate"] = httpx.DateStr(statDate)
	gainers, losers, highs, lows := []mover{}, []mover{}, []mover{}, []mover{}
	var breadth any
	sectors := []db.SectorHeatmapRow{}
	if statDate.Valid {
		for _, g := range []bool{true, false} {
			rows, err := s.Q.TopMovers(ctx, db.TopMoversParams{TradeDate: statDate, Gainers: g, Lim: 10})
			if err != nil {
				httpx.Fail(w, err)
				return
			}
			for _, m := range rows {
				mv := mover{Symbol: m.NseSymbol, Name: m.Name, Close: m.Close, ChangePct: httpx.Dec(m.ChangePct)}
				if g {
					gainers = append(gainers, mv)
				} else {
					losers = append(losers, mv)
				}
			}
			ext, err := s.Q.Week52Extremes(ctx, db.Week52ExtremesParams{TradeDate: statDate, Highs: g, Lim: 10})
			if err != nil {
				httpx.Fail(w, err)
				return
			}
			for _, m := range ext {
				mv := mover{Symbol: m.NseSymbol, Name: m.Name, Close: m.Close, ChangePct: httpx.Dec(m.ChangePct),
					High52w: httpx.Dec(m.High52w), Low52w: httpx.Dec(m.Low52w)}
				if g {
					highs = append(highs, mv)
				} else {
					lows = append(lows, mv)
				}
			}
		}
		b, err := s.Q.Week52Counts(ctx, statDate)
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		breadth = b
		if sectors, err = s.Q.SectorHeatmap(ctx, statDate); err != nil {
			httpx.Fail(w, err)
			return
		}
	}
	resp["gainers"], resp["losers"], resp["highs52w"], resp["lows52w"] = gainers, losers, highs, lows
	resp["breadth"], resp["sectors"] = breadth, sectors
	resp["moversUniverse"] = "Nifty 500"

	flows, err := s.Q.FiiDiiRecent(ctx, 10)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	sort.Slice(flows, func(i, j int) bool { return flows[i].TradeDate.Time.Before(flows[j].TradeDate.Time) })
	fii := map[string]any{"series": flows, "latest": nil}
	if len(flows) > 0 {
		fii["latest"] = flows[len(flows)-1]
	}
	resp["fiiDii"] = fii

	glob, err := s.Q.GlobalLatest(ctx)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	byS := map[string]db.GlobalQuote{}
	for _, g := range glob {
		byS[g.Symbol] = g
	}
	globals := []map[string]any{}
	for _, sym := range globalOrder {
		if g, ok := byS[sym]; ok {
			globals = append(globals, map[string]any{"symbol": sym, "label": globalLabels[sym],
				"close": g.Close, "changePct": httpx.Dec(g.ChangePct), "date": httpx.DateStr(g.QuoteDate)})
		}
	}
	resp["global"] = globals
	httpx.WriteJSON(w, http.StatusOK, resp)
}
