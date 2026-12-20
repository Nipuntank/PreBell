package analysis

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"prebell/api/internal/analysis"
	"prebell/api/internal/analysis/store"
	"prebell/api/internal/httpx"
)

func (s *handlers) newStore() *store.Store { return store.New(s.Pool, s.Q, s.Cfg.Location) }

func fail(w http.ResponseWriter, err error) {
	var bad *store.BadInput
	switch {
	case errors.As(err, &bad):
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": bad.Msg, "code": "bad_request"})
	case errors.Is(err, store.ErrDuplicateName):
		httpx.WriteJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "duplicate"})
	case errors.Is(err, pgx.ErrNoRows):
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not found", "code": "not_found"})
	default:
		slog.Error("phase6", "err", err)
		httpx.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal error", "code": "internal"})
	}
}

func badRequest(w http.ResponseWriter, msg string) {
	httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": msg, "code": "bad_request"})
}

// windowDays maps ?window= to days of history (default 1y).
func windowDays(r *http.Request) (int, string) {
	switch r.URL.Query().Get("window") {
	case "3m":
		return 92, "3m"
	case "6m":
		return 183, "6m"
	case "3y":
		return 3 * 366, "3y"
	case "5y":
		return 5 * 366, "5y"
	}
	return 366, "1y"
}

type bundle struct {
	prefs    analysis.Prefs
	pos      []analysis.Position
	exposure analysis.Exposure
	overlap  analysis.OverlapMatrix
	warnings []analysis.Warning
}

func (s *handlers) load(r *http.Request) (*bundle, error) {
	st := s.newStore()
	user := httpx.UserID(r)
	prefs, err := st.Prefs(r.Context(), user)
	if err != nil {
		return nil, err
	}
	pos, _, err := st.Positions(r.Context(), user)
	if err != nil {
		return nil, err
	}
	b := &bundle{prefs: prefs, pos: pos}
	b.exposure = analysis.LookThrough(pos)
	b.overlap = analysis.OverlapAll(store.Funds(pos))
	b.warnings = analysis.Concentration(b.exposure, &b.overlap, prefs)
	return b, nil
}

func (s *handlers) riskFor(r *http.Request, days int, prefs analysis.Prefs) (analysis.RiskMetrics, []store.SnapshotRow, error) {
	st := s.newStore()
	user := httpx.UserID(r)
	ctx := r.Context()
	if err := st.EnsureHistory(ctx, user, days, days/3); err != nil {
		return analysis.RiskMetrics{}, nil, err
	}
	from := st.Today().AddDate(0, 0, -days)
	snaps, err := st.Snapshots(ctx, user, from)
	if err != nil {
		return analysis.RiskMetrics{}, nil, err
	}
	bench, err := st.Benchmark(ctx, from.AddDate(0, 0, -10), st.Today())
	if err != nil {
		return analysis.RiskMetrics{}, nil, err
	}
	return analysis.Risk(store.RiskSeries(snaps), bench, prefs.RiskFreePct), snaps, nil
}

func (s *handlers) overview(w http.ResponseWriter, r *http.Request) {
	b, err := s.load(r)
	if err != nil {
		fail(w, err)
		return
	}
	st := s.newStore()
	ctx := r.Context()
	user := httpx.UserID(r)
	risk, _, err := s.riskFor(r, 366, b.prefs)
	if err != nil {
		fail(w, err)
		return
	}
	_, hs, err := st.Positions(ctx, user)
	if err != nil {
		fail(w, err)
		return
	}
	cost, err := st.CostCheck(ctx, hs)
	if err != nil {
		fail(w, err)
		return
	}
	sips, err := st.SIPs(ctx, user)
	if err != nil {
		fail(w, err)
		return
	}
	divs, err := st.Dividends(ctx, user)
	if err != nil {
		fail(w, err)
		return
	}
	missed := 0
	for _, x := range sips {
		missed += len(x.Missed)
	}
	top := b.exposure.Stocks
	if len(top) > 10 {
		top = top[:10]
	}
	var maxOverlap *analysis.OverlapPair
	if len(b.overlap.Pairs) > 0 {
		maxOverlap = &b.overlap.Pairs[0]
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"asOf": st.Today().Format("2006-01-02"),
		"exposure": map[string]any{"total": b.exposure.Total, "equityTotal": b.exposure.EquityTotal, "coveragePct": b.exposure.CoveragePct,
			"fundValue": b.exposure.FundValue, "topStocks": top, "sectors": b.exposure.Sectors, "mcap": b.exposure.Mcap,
			"assetTypes": b.exposure.AssetTypes, "missingFunds": b.exposure.MissingFunds, "stockCount": len(b.exposure.Stocks)},
		"overlap":   map[string]any{"funds": len(b.overlap.Funds), "maxPair": maxOverlap},
		"risk":      risk,
		"warnings":  b.warnings,
		"cost":      map[string]any{"regularFunds": len(cost.Rows), "yearlyExtra": cost.YearlyExtra, "tenYearExtra": cost.TenYear},
		"sips":      map[string]any{"count": len(sips), "missed": missed},
		"dividends": map[string]any{"received": divs.Received, "upcoming": divs.Upcoming, "recorded": divs.Recorded},
		"prefs":     b.prefs,
	})
}

func (s *handlers) exposure(w http.ResponseWriter, r *http.Request) {
	b, err := s.load(r)
	if err != nil {
		fail(w, err)
		return
	}
	funds := []map[string]any{}
	for _, p := range b.pos {
		if p.IsFund {
			funds = append(funds, map[string]any{"schemeCode": p.SchemeCode, "name": p.Name, "value": p.Value, "lines": len(p.Holdings), "portfolioAsOf": p.PortfolioAsOf})
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"exposure": b.exposure, "funds": funds})
}

func (s *handlers) overlap(w http.ResponseWriter, r *http.Request) {
	b, err := s.load(r)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"overlap": b.overlap, "warnAbovePct": b.prefs.FundOverlapPct})
}

func (s *handlers) risk(w http.ResponseWriter, r *http.Request) {
	st := s.newStore()
	prefs, err := st.Prefs(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	if v := r.URL.Query().Get("rf"); v != "" {
		rf, err := strconv.ParseFloat(v, 64)
		if err != nil || rf < 0 || rf > 20 {
			badRequest(w, "rf must be 0–20 (% a year)")
			return
		}
		prefs.RiskFreePct = rf
	}
	days, label := windowDays(r)
	m, snaps, err := s.riskFor(r, days, prefs)
	if err != nil {
		fail(w, err)
		return
	}
	// value series for the chart (market holdings) + NIFTY 50 rebased to the first value
	pts := store.RiskSeries(snaps)
	type pt struct {
		Date  string  `json:"date"`
		Value float64 `json:"value"`
	}
	series := make([]pt, 0, len(pts))
	growth := make([]pt, 0, len(pts))
	g := 100.0
	for i, p := range pts {
		series = append(series, pt{p.Date.Format("2006-01-02"), p.Value})
		if i > 0 && pts[i-1].Value > 0 {
			g *= (p.Value - p.Flow) / pts[i-1].Value
		}
		growth = append(growth, pt{p.Date.Format("2006-01-02"), roundTo(g, 3)})
	}
	bench := []pt{}
	if len(pts) > 0 {
		bs, err := st.Benchmark(r.Context(), pts[0].Date, pts[len(pts)-1].Date)
		if err == nil && len(bs) > 0 && bs[0].Value > 0 {
			for _, b := range bs {
				bench = append(bench, pt{b.Date.Format("2006-01-02"), roundTo(b.Value/bs[0].Value*100, 3)})
			}
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"window": label, "metrics": m, "values": series, "growth": growth, "benchmark": bench})
}

func roundTo(x float64, n int) float64 {
	p := 1.0
	for i := 0; i < n; i++ {
		p *= 10
	}
	return float64(int64(x*p+0.5)) / p
}

func (s *handlers) warnings(w http.ResponseWriter, r *http.Request) {
	b, err := s.load(r)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"warnings": b.warnings, "prefs": b.prefs})
}

func (s *handlers) cost(w http.ResponseWriter, r *http.Request) {
	st := s.newStore()
	_, hs, err := st.Positions(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	res, err := st.CostCheck(r.Context(), hs)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *handlers) sips(w http.ResponseWriter, r *http.Request) {
	rows, err := s.newStore().SIPs(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"sips": rows, "graceDays": analysis.SIPGraceDays})
}

func (s *handlers) dividends(w http.ResponseWriter, r *http.Request) {
	res, err := s.newStore().Dividends(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *handlers) snapshots(w http.ResponseWriter, r *http.Request) {
	st := s.newStore()
	days, _ := windowDays(r)
	rows, err := st.Snapshots(r.Context(), httpx.UserID(r), st.Today().AddDate(0, 0, -days))
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"snapshots": rows})
}

// backfill rebuilds the backfilled snapshot rows (e.g. after adding old transactions).
func (s *handlers) backfill(w http.ResponseWriter, r *http.Request) {
	days, _ := windowDays(r)
	n, err := s.newStore().Backfill(r.Context(), httpx.UserID(r), days)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"written": n})
}

func (s *handlers) getSettings(w http.ResponseWriter, r *http.Request) {
	p, err := s.newStore().Prefs(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"prefs": p, "defaults": analysis.DefaultPrefs()})
}

func (s *handlers) putSettings(w http.ResponseWriter, r *http.Request) {
	var p analysis.Prefs
	if err := httpx.ReadJSON(r, &p); err != nil {
		badRequest(w, "invalid JSON body")
		return
	}
	if msg := p.Validate(); msg != "" {
		badRequest(w, msg)
		return
	}
	if err := s.newStore().SavePrefs(r.Context(), httpx.UserID(r), p); err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"prefs": p})
}

func (s *handlers) rebalance(w http.ResponseWriter, r *http.Request) {
	st := s.newStore()
	ctx := r.Context()
	user := httpx.UserID(r)
	newMoney := 0.0
	if v := r.URL.Query().Get("newMoney"); v != "" {
		x, err := strconv.ParseFloat(v, 64)
		if err != nil || x < 0 || x > 1e12 {
			badRequest(w, "newMoney must be a positive amount")
			return
		}
		newMoney = x
	}
	targets, err := st.Targets(ctx, user)
	if err != nil {
		fail(w, err)
		return
	}
	actual, err := st.ActualByClass(ctx, user)
	if err != nil {
		fail(w, err)
		return
	}
	prefs, err := st.Prefs(ctx, user)
	if err != nil {
		fail(w, err)
		return
	}
	res := analysis.Rebalance(targets, actual, newMoney, prefs.DriftPct)
	buckets := []map[string]string{}
	for _, k := range []string{"equity", "debt", "hybrid", "gold", "silver", "real_estate", "cash", "other"} {
		buckets = append(buckets, map[string]string{"key": k, "label": analysis.RebalanceBuckets[k]})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"targets": targets, "result": res, "bandPct": prefs.DriftPct, "buckets": buckets})
}

func (s *handlers) putTargets(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Targets []analysis.Target `json:"targets"`
	}
	if err := httpx.ReadJSON(r, &body); err != nil {
		badRequest(w, "invalid JSON body")
		return
	}
	// zero targets are dropped (a bucket at 0% is the same as no target)
	var ts []analysis.Target
	for _, t := range body.Targets {
		if t.TargetPct != 0 {
			ts = append(ts, t)
		}
	}
	if err := analysis.ValidateTargets(ts); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.newStore().SetTargets(r.Context(), httpx.UserID(r), ts); err != nil {
		fail(w, err)
		return
	}
	s.rebalance(w, r)
}
