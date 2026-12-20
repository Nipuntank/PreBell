package analysis

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"prebell/api/internal/portfolio"
)

func d(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func near(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %v, want %v (±%v)", name, got, want, tol)
	}
}

// ---------- overlap ----------

func TestOverlapHandComputed(t *testing.T) {
	a := []FundHolding{{InstrumentID: 1, Name: "X", WeightPct: 40}, {InstrumentID: 2, Name: "Y", WeightPct: 30}, {InstrumentID: 3, Name: "Z", WeightPct: 30}}
	b := []FundHolding{{InstrumentID: 1, Name: "X", WeightPct: 20}, {InstrumentID: 2, Name: "Y", WeightPct: 50}, {InstrumentID: 4, Name: "W", WeightPct: 30}}
	o, common := Overlap(a, b)
	near(t, "overlap", o, 50, 1e-9) // min(40,20) + min(30,50)
	if len(common) != 2 || common[0].Key != "i:2" || common[0].Min != 30 {
		t.Fatalf("common = %+v", common)
	}
	// symmetric, identical = 100, disjoint = 0, debt/cash ignored
	o2, _ := Overlap(b, a)
	near(t, "symmetric", o2, 50, 1e-9)
	same, _ := Overlap(a, a)
	near(t, "identical", same, 100, 1e-9)
	withCash := append([]FundHolding{{Name: "TREPS", WeightPct: 10, AssetType: "cash"}}, a...)
	o3, _ := Overlap(withCash, []FundHolding{{Name: "TREPS", WeightPct: 10, AssetType: "cash"}})
	near(t, "cash ignored", o3, 0, 1e-9)
	// ISIN key when the instrument is unmapped
	o4, _ := Overlap([]FundHolding{{ISIN: "us0378331005", Name: "Apple", WeightPct: 5}}, []FundHolding{{ISIN: "US0378331005", Name: "Apple Inc", WeightPct: 3}})
	near(t, "isin key", o4, 3, 1e-9)
}

func TestOverlapMatrix(t *testing.T) {
	funds := []Position{
		{SchemeCode: 1, Name: "F1", IsFund: true, Value: 100, Holdings: []FundHolding{{InstrumentID: 1, WeightPct: 60}, {InstrumentID: 2, WeightPct: 40}}},
		{SchemeCode: 2, Name: "F2", IsFund: true, Value: 100, Holdings: []FundHolding{{InstrumentID: 1, WeightPct: 50}, {InstrumentID: 3, WeightPct: 50}}},
		{SchemeCode: 3, Name: "F3", IsFund: true, Value: 100},
	}
	m := OverlapAll(funds)
	if *m.Matrix[0][1] != 50 || *m.Matrix[1][0] != 50 || *m.Matrix[0][0] != 100 || m.Matrix[0][2] != nil || m.Matrix[2][2] != nil {
		t.Fatalf("matrix wrong: %v", m.Matrix)
	}
	if len(m.Pairs) != 1 || m.Pairs[0].CommonCount != 1 {
		t.Fatalf("pairs = %+v", m.Pairs)
	}
}

// ---------- look-through ----------

func TestLookThroughAggregation(t *testing.T) {
	pos := []Position{
		{Name: "Infosys", Symbol: "INFY", InstrumentID: 1, Value: 1000, AssetClass: "equity", AssetType: "stock", Sector: "IT", Mcap: "large"},
		{Name: "Flexi Fund", SchemeCode: 9, IsFund: true, Value: 2000, AssetClass: "equity", Holdings: []FundHolding{
			{InstrumentID: 1, Name: "Infosys Ltd", WeightPct: 50, AssetType: "equity", Sector: "IT", Mcap: "large"},
			{InstrumentID: 2, Name: "HDFC Bank", WeightPct: 30, AssetType: "equity", Sector: "Banks", Mcap: "large"},
			{Name: "Cash & equivalents", WeightPct: 20, AssetType: "cash"},
		}},
		{Name: "Unknown Fund", SchemeCode: 10, IsFund: true, Value: 1000, AssetClass: "equity"},
	}
	ex := LookThrough(pos)
	near(t, "total", ex.Total, 4000, 1e-9)
	near(t, "equity total", ex.EquityTotal, 1000+1600+1000, 1e-9)
	near(t, "coverage", ex.CoveragePct, 66.67, 0.01)
	if ex.Stocks[0].Key != "i:1" || ex.Stocks[0].Direct != 1000 || ex.Stocks[0].ViaFunds != 1000 || ex.Stocks[0].Pct != 50 {
		t.Fatalf("infosys row = %+v", ex.Stocks[0])
	}
	if len(ex.Stocks[0].Sources) != 2 {
		t.Fatalf("sources = %+v", ex.Stocks[0].Sources)
	}
	if ex.Stocks[1].Key != "i:2" || ex.Stocks[1].Total != 600 || ex.Stocks[1].Pct != 15 {
		t.Fatalf("hdfc row = %+v", ex.Stocks[1])
	}
	sec := map[string]float64{}
	for _, b := range ex.Sectors {
		sec[b.Key] = b.Value
	}
	if sec["IT"] != 2000 || sec["Banks"] != 600 || sec[fundsNoData] != 1000 {
		t.Fatalf("sectors = %+v", ex.Sectors)
	}
	at := map[string]float64{}
	for _, b := range ex.AssetTypes {
		at[b.Key] = b.Value
	}
	if at["equity"] != 3600 || at["cash"] != 400 {
		t.Fatalf("asset types = %+v", ex.AssetTypes)
	}
	if len(ex.MissingFunds) != 1 {
		t.Fatalf("missing = %v", ex.MissingFunds)
	}
	// weights that don't sum to 100 are normalised
	ex2 := LookThrough([]Position{{Name: "F", IsFund: true, Value: 1000, Holdings: []FundHolding{{InstrumentID: 1, WeightPct: 49}, {InstrumentID: 2, WeightPct: 49}}}})
	near(t, "normalised", ex2.Stocks[0].Total, 500, 1e-9)
}

func TestConcentrationWarnings(t *testing.T) {
	ex := Exposure{Stocks: []ExposureRow{{Name: "A", Symbol: "A", Pct: 16, Direct: 1, ViaFunds: 1}, {Name: "B", Pct: 9}},
		Sectors: []Bucket{{Key: "Banks", Label: "Banks", Pct: 30}, {Key: unknownSector, Pct: 60}}}
	ov := &OverlapMatrix{Funds: []OverlapFund{{Name: "F1"}, {Name: "F2"}}, Pairs: []OverlapPair{{A: 0, B: 1, OverlapPct: 62, CommonCount: 20}}}
	ws := Concentration(ex, ov, DefaultPrefs())
	if len(ws) != 3 {
		t.Fatalf("warnings = %+v", ws)
	}
	if ws[0].Kind != "stock" || ws[0].Severity != "high" { // 16 ≥ 1.5 × 10
		t.Fatalf("first = %+v", ws[0])
	}
	p := DefaultPrefs()
	p.SectorMaxPct = 35
	if n := len(Concentration(ex, nil, p)); n != 1 {
		t.Fatalf("configurable sector limit: %d warnings", n)
	}
	if got := ParsePrefs([]byte(`{"stockMaxPct":8,"riskFreePct":99}`)); got.StockMaxPct != 8 || got.RiskFreePct != 6.5 {
		t.Fatalf("prefs = %+v", got)
	}
}

// ---------- risk ----------

func TestRiskHandComputed(t *testing.T) {
	pts := []ValuePoint{{Date: d("2026-01-01"), Value: 100}, {Date: d("2026-01-02"), Value: 110}, {Date: d("2026-01-05"), Value: 99}, {Date: d("2026-01-06"), Value: 108.9}}
	rs := FlowAdjustedReturns(pts)
	if len(rs) != 3 {
		t.Fatalf("returns = %v", rs)
	}
	xs := []float64{rs[0].R, rs[1].R, rs[2].R}
	near(t, "r1", xs[0], 0.1, 1e-12)
	near(t, "r2", xs[1], -0.1, 1e-12)
	near(t, "r3", xs[2], 0.1, 1e-12)
	// sample std of (0.1, -0.1, 0.1) = sqrt(0.0266667/2) = 0.1154701
	near(t, "std", StdDev(xs), 0.1154701, 1e-6)
	near(t, "vol", Volatility(xs), 0.1154701*math.Sqrt(252), 1e-6)
	// Sharpe = (mean*252 − 0.065) / vol = (8.4 − 0.065) / 1.833030 = 4.547
	near(t, "sharpe", Sharpe(xs, 6.5), (0.1/3*252-0.065)/(0.1154701*math.Sqrt(252)), 1e-4)
	dd := MaxDrawdown(rs)
	near(t, "maxdd", dd.MaxPct, -10, 1e-9)
	if !dd.PeakDate.Equal(d("2026-01-02")) || !dd.TroughDate.Equal(d("2026-01-05")) || dd.Recovered {
		t.Fatalf("drawdown = %+v", dd)
	}
	rs2 := FlowAdjustedReturns(append(pts, ValuePoint{Date: d("2026-01-07"), Value: 120}))
	if !MaxDrawdown(rs2).Recovered {
		t.Fatal("expected recovery")
	}
}

func TestFlowAdjustedReturns(t *testing.T) {
	// 100 → 210 with 100 added that day = +10%, not +110%
	rs := FlowAdjustedReturns([]ValuePoint{{Date: d("2026-01-01"), Value: 100}, {Date: d("2026-01-02"), Value: 210, Flow: 100}})
	near(t, "r", rs[0].R, 0.10, 1e-12)
	// withdrawal: 200 → 95 with 100 taken out = −5%
	rs = FlowAdjustedReturns([]ValuePoint{{Date: d("2026-01-01"), Value: 200}, {Date: d("2026-01-02"), Value: 95, Flow: -100}})
	near(t, "r", rs[0].R, -0.025, 1e-12)
}

func TestBeta(t *testing.T) {
	var p, b []DailyReturn
	start := d("2026-01-01")
	for i := 0; i < 40; i++ {
		br := 0.01 * math.Sin(float64(i)*1.7)
		dt := start.AddDate(0, 0, i)
		b = append(b, DailyReturn{Date: dt, R: br})
		p = append(p, DailyReturn{Date: dt, R: 2*br + 0.001})
	}
	beta, n := Beta(p, b)
	near(t, "beta", beta, 2, 1e-9)
	if n != 40 {
		t.Fatalf("n = %d", n)
	}
	if bt, _ := Beta(p[:10], b[:10]); !math.IsNaN(bt) {
		t.Fatal("beta with < 20 days should be NaN")
	}
	// A full Risk() call over a series where the portfolio equals the index → beta 1, same vol.
	var pts, idx []ValuePoint
	v := 100.0
	for i, r := range b {
		if i == 0 {
			pts = append(pts, ValuePoint{Date: r.Date.AddDate(0, 0, -1), Value: v})
			idx = append(idx, ValuePoint{Date: r.Date.AddDate(0, 0, -1), Value: v})
		}
		v *= 1 + r.R
		pts = append(pts, ValuePoint{Date: r.Date, Value: v})
		idx = append(idx, ValuePoint{Date: r.Date, Value: v})
	}
	m := Risk(pts, idx, 6.5)
	if m.Beta == nil || *m.Beta != 1 || *m.VolatilityPct != *m.BenchVolPct {
		t.Fatalf("risk = %+v", m)
	}
}

// ---------- series ----------

func TestBuildSeries(t *testing.T) {
	dates := []time.Time{d("2026-01-01"), d("2026-01-02"), d("2026-01-05")}
	pos := []SeriesPos{
		{Key: "txn", Changes: []QtyChange{{Date: d("2026-01-02"), Qty: 10, Flow: 1000}},
			Prices: []PricePoint{{d("2026-01-01"), 100}, {d("2026-01-02"), 100}, {d("2026-01-05"), 110}}},
		// snapshot holding of 5 shares today after a 1:2 split on 5 Jan → 2.5 shares before
		{Key: "snap", BaseQty: 5, BaseCost: 400, Splits: []SplitEvent{{ExDate: d("2026-01-05"), Factor: 2}},
			Prices: []PricePoint{{d("2026-01-01"), 200}, {d("2026-01-05"), 100}}},
	}
	s := BuildSeries(pos, dates)
	want := []float64{500, 1500, 1600}
	for i, p := range s {
		near(t, "value "+p.Date.Format("01-02"), p.Value, want[i], 1e-9)
	}
	near(t, "flow day 2", s[1].Flow, 1000, 1e-9)
	near(t, "invested day 3", s[2].Invested, 1400, 1e-9)
	rs := FlowAdjustedReturns(ToValuePoints(s))
	near(t, "r day2", rs[0].R, 0, 1e-12)
	near(t, "r day3", rs[1].R, 100.0/1500, 1e-12)
	// full sale: value leaves with a matching negative flow → 0% return that day
	s2 := BuildSeries([]SeriesPos{{Changes: []QtyChange{{Date: d("2026-01-01"), Qty: 1, Flow: 100}, {Date: d("2026-01-05"), Qty: -1, Flow: -100}},
		Prices: []PricePoint{{d("2026-01-01"), 100}}}, {BaseQty: 1, Prices: []PricePoint{{d("2026-01-01"), 50}}}}, dates)
	rs2 := FlowAdjustedReturns(ToValuePoints(s2))
	near(t, "sale day", rs2[1].R, 0, 1e-12)
}

// ---------- cost check ----------

func f64(x float64) *float64 { return &x }

func TestDirectTwin(t *testing.T) {
	reg := Scheme{Code: 1, Name: "ICICI Prudential Large Cap Fund (erstwhile Bluechip Fund) - Growth", AMC: "ICICI Prudential Mutual Fund", Plan: "regular", Option: "growth", TER: f64(1.45)}
	cands := []Scheme{
		reg,
		{Code: 2, Name: "ICICI Prudential Large Cap Fund (erstwhile Bluechip Fund) - Direct Plan - IDCW", AMC: "ICICI Prudential Mutual Fund", Plan: "direct", Option: "idcw", TER: f64(0.9)},
		{Code: 3, Name: "ICICI Prudential Large Cap Fund (erstwhile Bluechip Fund) - Direct Plan - Growth", AMC: "ICICI Prudential Mutual Fund", Plan: "direct", Option: "growth", TER: f64(0.88), Active: true},
		{Code: 4, Name: "Axis Large Cap Fund - Direct Plan - Growth", AMC: "Axis Mutual Fund", Plan: "direct", Option: "growth"},
		{Code: 5, Name: "ICICI Prudential Large & Mid Cap Fund - Direct Plan - Growth", AMC: "ICICI Prudential Mutual Fund", Plan: "direct", Option: "growth"},
	}
	tw := FindDirectTwin(reg, cands)
	if tw == nil || tw.Code != 3 {
		t.Fatalf("twin = %+v", tw)
	}
	if NormalizeFundName("Parag Parikh Flexi Cap Fund - Direct Plan - Growth") != "parag parikh flexi cap" {
		t.Fatal(NormalizeFundName("Parag Parikh Flexi Cap Fund - Direct Plan - Growth"))
	}
	if FindDirectTwin(Scheme{Code: 9, Name: "Foo Fund - Growth", AMC: "X", Plan: "regular"}, cands) != nil {
		t.Fatal("unexpected twin")
	}
	row := CostCheck(reg, 500000, tw, 12)
	near(t, "yearly", *row.YearlyExtra, 2850, 0.5) // 5,00,000 × 0.57%
	near(t, "gap", *row.TERGap, 0.57, 1e-9)
	// 10 years: 5L × (1.1112^10 − 1.1055^10)
	want := 500000 * (math.Pow(1.1112, 10) - math.Pow(1.1055, 10))
	near(t, "10y", *row.TenYearExtra, want, 1)
}

// ---------- SIP tracker ----------

func TestSIPMissed(t *testing.T) {
	var tx []SIPTxn
	for _, s := range []string{"2026-01-05", "2026-02-05", "2026-04-06", "2026-05-05", "2026-06-05"} { // March missing; 5 Apr is a Sunday
		tx = append(tx, SIPTxn{Date: d(s), Amount: 5000})
	}
	st := TrackSIP(tx, d("2026-07-20"))
	if st.Day != 5 || st.Expected != 7 || st.Actual != 5 || st.Status != "missed_recent" {
		t.Fatalf("status = %+v", st)
	}
	if strings.Join(st.Missed, ",") != "2026-03-05,2026-07-05" {
		t.Fatalf("missed = %v", st.Missed)
	}
	if st.NextDue != "2026-08-05" || st.TotalInvested != 25000 {
		t.Fatalf("next = %s total = %v", st.NextDue, st.TotalInvested)
	}
	// inside the grace window the current month is "due", not missed
	st = TrackSIP(tx, d("2026-07-08"))
	if st.Status != "active" || st.NextDue != "2026-07-05" || len(st.Missed) != 1 {
		t.Fatalf("grace = %+v", st)
	}
	// stopped: two or more trailing misses are not counted as missed
	st = TrackSIP(tx[:4], d("2026-07-20"))
	if st.Status != "stopped" || st.Expected != 5 || len(st.Missed) != 1 || st.NextDue != "" {
		t.Fatalf("stopped = %+v", st)
	}
	// scheduled dates from the SIP generator win over allotment dates
	sch := d("2026-01-31")
	st = TrackSIP([]SIPTxn{{Date: d("2026-02-02"), Scheduled: &sch, Amount: 1000}}, d("2026-02-10"))
	if st.Day != 31 || st.NextDue != "2026-02-28" {
		t.Fatalf("scheduled = %+v", st)
	}
}

// ---------- dividends ----------

func TestDividendIncome(t *testing.T) {
	acts := []DividendAction{
		{InstrumentID: 1, Symbol: "A", ExDate: d("2026-06-10"), PerShare: 5},
		{InstrumentID: 1, Symbol: "A", ExDate: d("2026-12-10"), PerShare: 6},
		{InstrumentID: 2, Symbol: "B", ExDate: d("2026-03-01"), PerShare: 2},
	}
	qty := func(id int64, ex time.Time) (float64, bool) {
		if id == 1 && ex.After(d("2026-07-01")) {
			return 20, false
		}
		if id == 1 {
			return 10, false
		}
		return 0, false // B bought after its ex-date
	}
	rows, rec, up := DividendIncome(acts, qty, d("2026-12-01"))
	if len(rows) != 2 || rec != 50 || up != 120 || !rows[0].Upcoming {
		t.Fatalf("rows=%+v rec=%v up=%v", rows, rec, up)
	}
}

// ---------- rebalance ----------

func TestRebalance(t *testing.T) {
	ts := []Target{{Bucket: "equity", TargetPct: 60}, {Bucket: "debt", TargetPct: 40}}
	if err := ValidateTargets(ts); err != nil {
		t.Fatal(err)
	}
	r := Rebalance(ts, map[string]float64{"equity": 80, "debt": 20}, 0, 5)
	got := map[string]RebalanceRow{}
	for _, x := range r.Rows {
		got[x.Bucket] = x
	}
	if got["equity"].Action != "trim" || got["equity"].Amount != 20 || got["debt"].Action != "add" || got["debt"].Amount != 20 {
		t.Fatalf("rows = %+v", r.Rows)
	}
	if got["equity"].DriftPct != 20 || !got["equity"].OutOfBand || r.MaxDrift != 20 {
		t.Fatalf("drift = %+v", got["equity"])
	}
	// add-only with ₹20: new total 120 → debt target 48, gap 28 > 20 → all 20 to debt
	r = Rebalance(ts, map[string]float64{"equity": 80, "debt": 20}, 20, 5)
	for _, x := range r.Rows {
		if x.Bucket == "debt" && x.AddNew != 20 || x.Bucket == "equity" && x.AddNew != 0 {
			t.Fatalf("add-only = %+v", r.Rows)
		}
	}
	// gold held without a target → target 0 → trim
	r = Rebalance(ts, map[string]float64{"equity": 60, "debt": 30, "gold": 10}, 0, 5)
	for _, x := range r.Rows {
		if x.Bucket == "gold" && (x.Action != "trim" || x.Amount != 10) {
			t.Fatalf("gold = %+v", x)
		}
	}
	for _, bad := range [][]Target{{{Bucket: "equity", TargetPct: 60}}, {{Bucket: "crypto", TargetPct: 100}}, {{Bucket: "equity", TargetPct: 50}, {Bucket: "equity", TargetPct: 50}}} {
		if ValidateTargets(bad) == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}
}

// ---------- conversion ----------

func TestConversionValidationAndFIFO(t *testing.T) {
	today := d("2026-12-01")
	q := decimal.NewFromInt(10)
	buys := []DatedBuy{{Date: d("2024-01-10"), Qty: decimal.NewFromInt(4), Price: decimal.NewFromInt(100)}, {Date: d("2025-03-05"), Qty: decimal.NewFromInt(6), Price: decimal.NewFromInt(150)}}
	if err := ValidateConversion(q, buys, today); err != nil {
		t.Fatal(err)
	}
	bad := append([]DatedBuy(nil), buys...)
	bad[1].Qty = decimal.NewFromInt(5)
	if err := ValidateConversion(q, bad, today); err == nil || !strings.Contains(err.Error(), "must match") {
		t.Fatalf("qty mismatch not caught: %v", err)
	}
	future := append([]DatedBuy(nil), buys...)
	future[0].Date = d("2026-12-02")
	if ValidateConversion(q, future, today) == nil {
		t.Fatal("future date accepted")
	}
	if ValidateConversion(q, nil, today) == nil {
		t.Fatal("empty accepted")
	}
	neg := append([]DatedBuy(nil), buys...)
	neg[0].Price = decimal.NewFromInt(-1)
	if ValidateConversion(q, neg, today) == nil {
		t.Fatal("negative price accepted")
	}
	// The buys become portfolio_txn rows; FIFO replay gives two lots, oldest first, avg 130.
	var txns []portfolio.Txn
	for i, b := range buys {
		p := b.Price
		txns = append(txns, portfolio.Txn{ID: int64(i + 1), Date: b.Date, Kind: "buy", Qty: b.Qty, Price: &p})
	}
	res, err := portfolio.Recompute(txns, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Lots) != 2 || !res.Lots[0].BuyDate.Equal(d("2024-01-10")) || !res.Qty.Equal(q) || !res.AvgCost.Equal(decimal.NewFromInt(130)) {
		t.Fatalf("lots = %+v avg = %s", res.Lots, res.AvgCost)
	}
	// a later sale of 5 consumes the 2024 lot first
	p := decimal.NewFromInt(200)
	txns = append(txns, portfolio.Txn{ID: 3, Date: d("2026-06-01"), Kind: "sell", Qty: decimal.NewFromInt(5), Price: &p})
	res, _ = portfolio.Recompute(txns, nil)
	if len(res.Lots) != 1 || !res.Lots[0].Qty.Equal(decimal.NewFromInt(5)) || !res.Lots[0].CostPerUnit.Equal(decimal.NewFromInt(150)) {
		t.Fatalf("after sale lots = %+v", res.Lots)
	}
}

// ---------- screener ----------

func raw(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func TestScreenerSQLIsParameterised(t *testing.T) {
	evil := "IT'); drop table app_user; --"
	req := ScreenRequest{Filters: []ScreenFilter{
		{Field: "pe", Op: "lte", Value: raw(25)},
		{Field: "roe", Op: "between", Value: raw([]float64{15, 60})},
		{Field: "sector", Op: "in", Value: raw([]string{evil, "Banks"})},
		{Field: "mcap_bucket", Op: "in", Value: raw([]string{"Large"})},
		{Field: "is_nifty500", Op: "eq", Value: raw(true)},
	}, Sort: "roe_desc", Limit: 50}
	sql, args, err := BuildScreenSQL(req, ScreenCaps{HasValuation: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sql, "drop table") || strings.Contains(sql, "Banks") {
		t.Fatal("user value leaked into SQL text")
	}
	if len(args) != 7 { // 25, 15, 60, sectors, buckets, true, limit
		t.Fatalf("args = %v", args)
	}
	if args[3].([]string)[0] != evil || args[4].([]string)[0] != "large" || args[6] != 50 {
		t.Fatalf("args = %v", args)
	}
	for _, want := range []string{"pe <= $1::numeric", "roe between $2::numeric and $3::numeric", "sector = any($4::text[])", "order by roe desc nulls last", "limit $7", "valuation_daily"} {
		if !strings.Contains(sql, want) {
			t.Fatalf("sql missing %q:\n%s", want, sql)
		}
	}
	sqlNoVal, _, _ := BuildScreenSQL(ScreenRequest{}, ScreenCaps{})
	if strings.Contains(sqlNoVal, "valuation_daily") || !strings.Contains(sqlNoVal, "i.is_nifty500") {
		t.Fatal("caps / default universe not applied")
	}

	bad := []ScreenRequest{
		{Filters: []ScreenFilter{{Field: "pe; drop table x", Op: "lte", Value: raw(1)}}},
		{Filters: []ScreenFilter{{Field: "pe", Op: "like", Value: raw(1)}}},
		{Filters: []ScreenFilter{{Field: "pe", Op: "lte", Value: raw("1 or 1=1")}}},
		{Filters: []ScreenFilter{{Field: "roe", Op: "between", Value: raw([]float64{9, 1})}}},
		{Filters: []ScreenFilter{{Field: "signal", Op: "in", Value: raw([]string{"strong buy"})}}},
		{Sort: "pe desc; drop"},
		{Sort: "name_asc"},
		{Universe: "everything"},
	}
	for i, b := range bad {
		if _, _, err := BuildScreenSQL(b, ScreenCaps{}); err == nil {
			t.Errorf("bad request %d accepted", i)
		}
	}
	if got := NewMatches([]int64{1, 2, 3}, []int64{3, 4, 2, 9}); len(got) != 2 || got[0] != 4 || got[1] != 9 {
		t.Fatalf("new matches = %v", got)
	}
}

func TestLookThroughGoldSilverBuckets(t *testing.T) {
	pos := []Position{
		// Gold ETF disclosure: bullion line (no ISIN) + cash.
		{Name: "Tata Gold Exchange Traded Fund", SchemeCode: 1, IsFund: true, Value: 1000, AssetClass: "gold", Holdings: []FundHolding{
			{Name: "GOLD PHYSICAL - -PURITY 995", WeightPct: 97.33, AssetType: "other"},
			{Name: "Cash & equivalents", WeightPct: 2.67, AssetType: "cash"},
		}},
		// FoF → ETF units.
		{Name: "ICICI Prudential Silver ETF FOF", SchemeCode: 2, IsFund: true, Value: 500, AssetClass: "silver", Holdings: []FundHolding{
			{Name: "ICICI Prudential Silver ETF", ISIN: "INF109KC1Y56", WeightPct: 100, AssetType: "other"},
		}},
		// A gold fund whose underlying line does not say "gold" still lands in gold.
		{Name: "SBI GOLD FUND", SchemeCode: 3, IsFund: true, Value: 200, AssetClass: "gold", Holdings: []FundHolding{
			{Name: "SBI ETF", ISIN: "INF200KA16D8", WeightPct: 100, AssetType: "other"},
		}},
		// Other "other" lines (REITs, MF units) stay "other"; "Goldman" is not gold.
		{Name: "Flexi", SchemeCode: 4, IsFund: true, Value: 100, AssetClass: "equity", Holdings: []FundHolding{
			{Name: "Embassy Office Parks REIT", WeightPct: 50, AssetType: "other"},
			{Name: "Goldman Sachs Liquid Fund", WeightPct: 50, AssetType: "other"},
		}},
	}
	ex := LookThrough(pos)
	at := map[string]Bucket{}
	for _, b := range ex.AssetTypes {
		at[b.Key] = b
	}
	near(t, "gold", at["gold"].Value, 973.3+200, 1e-6)
	near(t, "silver", at["silver"].Value, 500, 1e-6)
	near(t, "cash", at["cash"].Value, 26.7, 1e-6)
	near(t, "other", at["other"].Value, 100, 1e-6)
	if at["gold"].Label != "Gold" || at["silver"].Label != "Silver" {
		t.Fatalf("labels = %+v", ex.AssetTypes)
	}
	if ex.EquityTotal != 0 || len(ex.MissingFunds) != 0 {
		t.Fatalf("equity %v missing %v", ex.EquityTotal, ex.MissingFunds)
	}
}
