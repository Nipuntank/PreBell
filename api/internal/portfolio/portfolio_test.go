package portfolio

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func d(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}
func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }
func decp(s string) *decimal.Decimal {
	v := dec(s)
	return &v
}
func eqDec(t *testing.T, name string, got decimal.Decimal, want string) {
	t.Helper()
	if !got.Equal(dec(want)) {
		t.Errorf("%s = %s, want %s", name, got, want)
	}
}

// ---------- XIRR ----------

func TestXIRRExcelExample(t *testing.T) {
	// Microsoft's XIRR documentation example: result 0.373362535 (37.34%).
	flows := []Flow{
		{d("2008-01-01"), -10000}, {d("2008-03-01"), 2750}, {d("2008-10-30"), 4250},
		{d("2009-02-15"), 3250}, {d("2009-04-01"), 2750},
	}
	r, err := XIRR(flows)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(r-0.373362535) > 1e-6 {
		t.Fatalf("xirr = %.9f, want 0.373362535", r)
	}
}

func TestXIRRSimpleAndNegative(t *testing.T) {
	cases := []struct {
		flows []Flow
		want  float64
	}{
		{[]Flow{{d("2021-01-01"), -1000}, {d("2022-01-01"), 1100}}, 0.10},   // 365 days
		{[]Flow{{d("2021-01-01"), -1000}, {d("2022-01-01"), 500}}, -0.50},   // loss
		{[]Flow{{d("2021-01-01"), -1000}, {d("2022-01-01"), 1}}, -0.999},    // near -100%: bisection territory
		{[]Flow{{d("2020-01-01"), -1000}, {d("2021-01-01"), 1100}}, math.Pow(1.1, 365.0/366) - 1}, // leap year
		// monthly SIP of 1000 for 12 months, worth 12,800 a month after the last instalment (Excel: 0.11497...)
	}
	for i, c := range cases {
		r, err := XIRR(c.flows)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if math.Abs(r-c.want) > 1e-6 {
			t.Errorf("case %d: xirr = %.8f, want %.8f", i, r, c.want)
		}
	}
}

func TestXIRRSIPAgainstNPV(t *testing.T) {
	var flows []Flow
	for m := 0; m < 12; m++ {
		flows = append(flows, Flow{time.Date(2024, time.Month(1+m), 5, 0, 0, 0, 0, time.UTC), -1000})
	}
	flows = append(flows, Flow{d("2025-02-05"), 12800})
	r, err := XIRR(flows)
	if err != nil {
		t.Fatal(err)
	}
	// verify by NPV ≈ 0 at r (independent of the solver path)
	npv := 0.0
	for _, f := range flows {
		npv += f.Amount / math.Pow(1+r, f.Date.Sub(flows[0].Date).Hours()/24/365)
	}
	if math.Abs(npv) > 1e-4 || r < 0.10 || r > 0.13 {
		t.Fatalf("xirr %.6f npv %.6f", r, npv)
	}
}

func TestXIRRNoSolution(t *testing.T) {
	if _, err := XIRR([]Flow{{d("2021-01-01"), -1000}, {d("2022-01-01"), -5}}); !errors.Is(err, ErrXIRRNoSolution) {
		t.Fatalf("want no solution, got %v", err)
	}
	if _, err := XIRR([]Flow{{d("2021-01-01"), -1000}}); err == nil {
		t.Fatal("want error for a single flow")
	}
}

// ---------- FIFO engine ----------

func TestRecomputeFIFOAndAvgCost(t *testing.T) {
	txns := []Txn{
		{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("10"), Price: decp("100"), Charges: dec("10")},
		{ID: 2, Date: d("2024-06-01"), Kind: "buy", Qty: dec("10"), Price: decp("120")},
		{ID: 3, Date: d("2025-03-01"), Kind: "sell", Qty: dec("15"), Price: decp("150"), Charges: dec("5")},
	}
	r, err := Recompute(txns, nil)
	if err != nil {
		t.Fatal(err)
	}
	eqDec(t, "qty", r.Qty, "5")
	eqDec(t, "avg", r.AvgCost, "120")
	eqDec(t, "invested", r.Invested, "600")
	// cost of 15 sold = 10*101 + 5*120 = 1610; proceeds 2250-5 = 2245
	eqDec(t, "realised", r.Realised, "635")
	if len(r.Lots) != 1 || *r.Lots[0].BuyTxnID != 2 || !r.Lots[0].Qty.Equal(dec("5")) {
		t.Fatalf("lots = %+v", r.Lots)
	}
	if len(r.Flows) != 3 || r.Flows[0].Amount != -1010 || r.Flows[2].Amount != 2245 {
		t.Fatalf("flows = %+v", r.Flows)
	}
}

func TestRecomputeWeightedAverageBeforeSell(t *testing.T) {
	r, err := Recompute([]Txn{
		{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("10"), Price: decp("100")},
		{ID: 2, Date: d("2024-02-01"), Kind: "sip", Qty: dec("30"), Price: decp("140")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	eqDec(t, "avg", r.AvgCost, "130") // (1000 + 4200) / 40
	eqDec(t, "invested", r.Invested, "5200")
}

func TestRecomputeOversell(t *testing.T) {
	_, err := Recompute([]Txn{
		{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("10"), Price: decp("100")},
		{ID: 2, Date: d("2024-01-05"), Kind: "sell", Qty: dec("11"), Price: decp("100")},
	}, nil)
	var oe *OversellError
	if !errors.As(err, &oe) || !oe.Held.Equal(dec("10")) {
		t.Fatalf("want oversell, got %v", err)
	}
}

func TestRecomputeSameDayBuyBeforeSell(t *testing.T) {
	r, err := Recompute([]Txn{
		{ID: 2, Date: d("2024-01-01"), Kind: "sell", Qty: dec("5"), Price: decp("110")},
		{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("10"), Price: decp("100")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	eqDec(t, "qty", r.Qty, "5")
	eqDec(t, "realised", r.Realised, "50")
}

func TestRecomputeDividendAndUnknownKind(t *testing.T) {
	r, err := Recompute([]Txn{
		{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("10"), Price: decp("100")},
		{ID: 2, Date: d("2024-05-01"), Kind: "dividend", Qty: dec("0"), Amount: decp("55")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	eqDec(t, "realised", r.Realised, "55")
	if _, err := Recompute([]Txn{{ID: 1, Date: d("2024-01-01"), Kind: "gift", Qty: dec("1")}}, nil); !errors.Is(err, ErrBadTxn) {
		t.Fatalf("want ErrBadTxn, got %v", err)
	}
}

// ---------- corporate actions ----------

func TestSplitAdjustsLotsBoughtBeforeExDate(t *testing.T) {
	split := CorpAction{ID: 1, Kind: "split", ExDate: d("2024-03-01"), RatioFrom: dec("1"), RatioTo: dec("5")}
	r, err := Recompute([]Txn{
		{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("10"), Price: decp("500")},
		{ID: 2, Date: d("2024-03-01"), Kind: "buy", Qty: dec("10"), Price: decp("110")}, // on ex-date: post-split price
	}, []CorpAction{split})
	if err != nil {
		t.Fatal(err)
	}
	eqDec(t, "qty", r.Qty, "60")
	eqDec(t, "lot1 qty", r.Lots[0].Qty, "50")
	eqDec(t, "lot1 cost", r.Lots[0].CostPerUnit, "100")
	eqDec(t, "lot2 qty", r.Lots[1].Qty, "10")
	eqDec(t, "invested", r.Invested, "6100")
	if !r.Lots[0].BuyDate.Equal(d("2024-01-01")) {
		t.Fatal("split must keep the original acquisition date")
	}
}

func TestSellAfterSplitUsesAdjustedLots(t *testing.T) {
	split := CorpAction{Kind: "split", ExDate: d("2024-03-01"), RatioFrom: dec("1"), RatioTo: dec("2")}
	r, err := Recompute([]Txn{
		{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("10"), Price: decp("200")},
		{ID: 2, Date: d("2024-04-01"), Kind: "sell", Qty: dec("15"), Price: decp("120")}, // 15 > 10 only valid after split
	}, []CorpAction{split})
	if err != nil {
		t.Fatal(err)
	}
	eqDec(t, "qty", r.Qty, "5")
	eqDec(t, "realised", r.Realised, "300") // 1800 - 15*100
}

func TestBonusCreatesZeroCostLot(t *testing.T) {
	// 1:1 bonus (old:new = 1:1)
	bonus := CorpAction{Kind: "bonus", ExDate: d("2024-06-10"), RatioFrom: dec("1"), RatioTo: dec("1")}
	r, err := Recompute([]Txn{{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("10"), Price: decp("300")}}, []CorpAction{bonus})
	if err != nil {
		t.Fatal(err)
	}
	eqDec(t, "qty", r.Qty, "20")
	eqDec(t, "avg", r.AvgCost, "150")
	eqDec(t, "invested", r.Invested, "3000")
	if !r.Lots[1].Bonus || !r.Lots[1].CostPerUnit.IsZero() || !r.Lots[1].BuyDate.Equal(d("2024-06-10")) {
		t.Fatalf("bonus lot = %+v", r.Lots[1])
	}
	// 1 bonus for every 2 held, 15 held → 7 whole shares (fraction paid in cash)
	b2 := CorpAction{Kind: "bonus", ExDate: d("2024-06-10"), RatioFrom: dec("2"), RatioTo: dec("1")}
	r2, _ := Recompute([]Txn{{ID: 1, Date: d("2024-01-01"), Kind: "buy", Qty: dec("15"), Price: decp("100")}}, []CorpAction{b2})
	eqDec(t, "qty", r2.Qty, "22")
}

func TestAdjustSnapshot(t *testing.T) {
	q, a := AdjustSnapshot(dec("10"), dec("1000"), CorpAction{Kind: "split", ExDate: d("2024-01-01"), RatioFrom: dec("1"), RatioTo: dec("10")})
	eqDec(t, "qty", q, "100")
	eqDec(t, "avg", a, "100")
	q, a = AdjustSnapshot(dec("10"), dec("90"), CorpAction{Kind: "bonus", ExDate: d("2024-01-01"), RatioFrom: dec("1"), RatioTo: dec("2")})
	eqDec(t, "qty", q, "30")
	eqDec(t, "avg", a, "30")
	// invalid ratio: unchanged
	q, _ = AdjustSnapshot(dec("10"), dec("90"), CorpAction{Kind: "split", RatioFrom: dec("0"), RatioTo: dec("2")})
	eqDec(t, "qty", q, "10")
}

// ---------- valuation ----------

func TestResolveStockPrice(t *testing.T) {
	ist, _ := time.LoadLocation("Asia/Kolkata")
	qt := time.Date(2026, 12, 1, 10, 0, 0, 0, ist)
	cd := d("2026-11-30")
	p := ResolveStockPrice(PriceInputs{QuoteLTP: decp("105"), QuoteChange: decp("5"), QuotedAt: &qt, CloseDate: &cd, Close: decp("100"), ClosePrev: decp("98")}, ist)
	if p.Source != "quote" || !p.Value.Equal(dec("105")) || !p.DayChange.Equal(dec("5")) {
		t.Fatalf("got %+v", p)
	}
	old := time.Date(2026, 11, 28, 15, 30, 0, 0, ist)
	p = ResolveStockPrice(PriceInputs{QuoteLTP: decp("99"), QuotedAt: &old, CloseDate: &cd, Close: decp("100"), ClosePrev: decp("98")}, ist)
	if p.Source != "close" || !p.Value.Equal(dec("100")) || !p.DayChange.Equal(dec("2")) {
		t.Fatalf("stale quote should fall back to close: %+v", p)
	}
	if ResolveStockPrice(PriceInputs{}, ist).Value != nil {
		t.Fatal("no data → nil price")
	}
}

func TestComputeMetrics(t *testing.T) {
	m := ComputeMetrics(dec("10"), dec("100"), Price{Value: decp("120"), DayChange: decp("-3")})
	eqDec(t, "invested", m.Invested, "1000")
	eqDec(t, "value", m.Value, "1200")
	eqDec(t, "pnl", m.PnL, "200")
	eqDec(t, "pnl%", *m.PnLPct, "20")
	eqDec(t, "day", *m.DayChange, "-30")
	eqDec(t, "day%", *m.DayChangePct, "-2.44") // -3 / 123
	m = ComputeMetrics(dec("10"), dec("100"), Price{})
	if !m.PriceMissing || !m.Value.Equal(dec("1000")) {
		t.Fatalf("missing price: %+v", m)
	}
}

func TestTaxTerm(t *testing.T) {
	if TaxTerm(d("2025-01-10"), d("2026-01-10"), true) != "short" {
		t.Error("exactly 12 months is still short-term")
	}
	if TaxTerm(d("2025-01-10"), d("2026-01-11"), true) != "long" {
		t.Error("more than 12 months is long-term")
	}
	if TaxTerm(d("2020-01-10"), d("2026-01-11"), false) != "slab" {
		t.Error("non-equity → slab")
	}
	if !LongTermFrom(d("2025-01-10")).Equal(d("2026-01-11")) {
		t.Error("LongTermFrom")
	}
}

func TestMFClassification(t *testing.T) {
	cases := map[[2]string]string{
		{"Equity Scheme - Flexi Cap Fund", "PPFAS"}:                      "equity",
		{"Debt Scheme - Liquid Fund", "X Liquid"}:                        "debt",
		{"Hybrid Scheme - Aggressive Hybrid Fund", "Y"}:                  "hybrid",
		{"Other Scheme - Index Funds", "HDFC Index Nifty 50"}:            "equity",
		{"Other Scheme - Index Funds", "Bharat Bond Index Fund April 2030"}: "debt",
		{"Other Scheme - FoF Domestic", "SBI Gold Fund"}:                 "gold",
		{"Other Scheme - FoF Domestic", "ICICI Prudential Silver ETF FOF"}: "silver",
	}
	for in, want := range cases {
		if got := MFAssetClass(in[0], in[1]); got != want {
			t.Errorf("%v → %s, want %s", in, got, want)
		}
	}
	if !MFIsEquityTaxed("Hybrid Scheme - Arbitrage Fund", "Z") || MFIsEquityTaxed("Debt Scheme - Gilt Fund", "G") {
		t.Error("equity-taxed classification")
	}
}

func TestValueManual(t *testing.T) {
	rates := MetalRates{"gold_999": RatePerGram(dec("78500"), "10g"), "gold_916": RatePerGram(dec("71900"), "10g")}
	p := "916"
	v := ValueManual(ManualAsset{Kind: "physical_gold", Qty: decp("20"), Purity: &p, Invested: decp("120000")}, rates, d("2026-12-01"))
	eqDec(t, "gold value", v.Value, "143800") // 20 g × 7,190
	eqDec(t, "gold pnl", v.PnL, "23800")
	if v.Method != "ibja_rate" || v.AssetClass != "gold" {
		t.Fatalf("%+v", v)
	}
	sgb := ValueManual(ManualAsset{Kind: "sgb", Qty: decp("8"), Invested: decp("40000")}, rates, d("2026-12-01"))
	eqDec(t, "sgb", sgb.Value, "62800")
	// FD 1,00,000 at 7% for exactly 1 year (365 days) compounded quarterly = 107185.90
	fd := ValueManual(ManualAsset{Kind: "fd", Invested: decp("100000"), Meta: map[string]any{"rate": 7.0, "start_date": "2025-01-01"}}, rates, d("2026-01-01"))
	eqDec(t, "fd", fd.Value, "107185.9")
	cash := ValueManual(ManualAsset{Kind: "cash", Value: decp("5000")}, rates, d("2026-01-01"))
	eqDec(t, "cash", cash.Value, "5000")
	noRate := ValueManual(ManualAsset{Kind: "physical_silver", Qty: decp("100"), Invested: decp("9000")}, rates, d("2026-01-01"))
	if noRate.Method != "invested" || !noRate.Value.Equal(dec("9000")) {
		t.Fatalf("no silver rate → invested: %+v", noRate)
	}
}

func TestAllocation(t *testing.T) {
	s := Allocation(map[string]decimal.Decimal{"a": dec("50"), "b": dec("30"), "c": dec("15"), "d": dec("5")}, map[string]string{"a": "A"}, 2)
	if len(s) != 3 || s[0].Label != "A" || !s[0].Pct.Equal(dec("50")) || s[2].Key != "others" || !s[2].Value.Equal(dec("20")) || !s[2].Pct.Equal(dec("20")) {
		t.Fatalf("%+v", s)
	}
}

// ---------- SIP ----------

func TestSIPDatesClamp(t *testing.T) {
	got := SIPDates(d("2024-01-31"), d("2024-04-30"), 31)
	want := []string{"2024-01-31", "2024-02-29", "2024-03-31", "2024-04-30"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if !got[i].Equal(d(want[i])) {
			t.Errorf("%d: %s want %s", i, got[i].Format("2006-01-02"), want[i])
		}
	}
	if g := SIPDates(d("2024-01-10"), d("2024-03-09"), 5); len(g) != 2 || !g[0].Equal(d("2024-02-05")) {
		t.Fatalf("first date must be on/after start: %v", g)
	}
}

func TestGenerateSIP(t *testing.T) {
	navs := []NavPoint{
		{d("2024-01-05"), dec("50")},
		{d("2024-02-06"), dec("40")}, // 5 Feb holiday → next NAV day
		{d("2024-03-05"), dec("62.5")},
	}
	ins, err := GenerateSIP(dec("5000"), 5, d("2024-01-01"), d("2024-04-30"), d("2024-03-28"), navs)
	if err != nil {
		t.Fatal(err)
	}
	if len(ins) != 3 { // April date is after historyEnd → not yet allotted
		t.Fatalf("got %d instalments", len(ins))
	}
	// stamp duty 0.005% of 5000 = 0.25; units = 4999.75 / 50 = 99.995
	eqDec(t, "stamp", ins[0].StampDuty, "0.25")
	eqDec(t, "units", ins[0].Units, "99.995")
	if !ins[1].NavDate.Equal(d("2024-02-06")) {
		t.Errorf("holiday shift: %s", ins[1].NavDate)
	}
	eqDec(t, "units2", ins[1].Units, "124.994") // 4999.75/40 = 124.99375 → 124.994

	_, err = GenerateSIP(dec("5000"), 5, d("2023-11-01"), d("2024-02-28"), d("2024-03-28"), navs)
	var nm *ErrNavMissing
	if !errors.As(err, &nm) || len(nm.Dates) != 2 {
		t.Fatalf("want 2 missing dates (Nov, Dec 2023), got %v", err)
	}
	if _, err := GenerateSIP(dec("0"), 5, d("2024-01-01"), d("2024-02-01"), d("2024-02-01"), navs); !errors.Is(err, ErrSIPInput) {
		t.Fatal("zero amount must fail")
	}
	// before July 2020: no stamp duty
	old, _ := GenerateSIP(dec("1000"), 1, d("2020-06-01"), d("2020-06-30"), d("2020-06-30"), []NavPoint{{d("2020-06-01"), dec("10")}})
	if len(old) != 1 || !old[0].StampDuty.IsZero() || !old[0].Units.Equal(dec("100")) {
		t.Fatalf("pre-2020 SIP: %+v", old)
	}
}

func TestBenchmark(t *testing.T) {
	series := []IndexPoint{{d("2024-01-01"), dec("20000")}, {d("2024-07-01"), dec("22000")}, {d("2025-01-01"), dec("24000")}}
	b := Benchmark([]Flow{{d("2024-01-01"), -10000}, {d("2024-07-02"), -11000}}, series, d("2025-01-01"))
	if b == nil {
		t.Fatal("nil benchmark")
	}
	// 0.5 + 0.5 units × 24000 = 24000
	eqDec(t, "bench value", b.Value, "24000")
	if b.XIRR == nil || *b.XIRR <= 0 {
		t.Fatal("bench xirr")
	}
	if Benchmark([]Flow{{d("2023-01-01"), -1}}, series, d("2025-01-01")) != nil {
		t.Fatal("flows before index history → nil")
	}
}

// ---------- import diff ----------

func TestMarkPreview(t *testing.T) {
	i1, i2, i3 := int64(1), int64(2), int64(3)
	s1 := int32(122639)
	p := Preview{Source: "csv_zerodha", Accounts: []PreviewAccount{{Key: "zerodha:main"}}, Rows: []PreviewRow{
		{RowID: "r1", AccountKey: "zerodha:main", InstrumentID: &i1, Qty: dec("10"), AvgCost: decp("100")},  // duplicate
		{RowID: "r2", AccountKey: "zerodha:main", InstrumentID: &i2, Qty: dec("12"), AvgCost: decp("50")},   // changed
		{RowID: "r3", AccountKey: "zerodha:main", InstrumentID: &i3, Qty: dec("5")},                       // new, cost unknown
		{RowID: "r4", AccountKey: "zerodha:main", Qty: dec("5"), Name: "UNKNOWN"},                         // unmatched
		{RowID: "r5", AccountKey: "zerodha:main", SchemeCode: &s1, Qty: dec("10"), TxnsComplete: true,
			Txns: []PreviewTxn{{ExternalID: "a"}, {ExternalID: "b"}}}, // new via txns
	}}
	in := MarkInput{
		AccountIDs: map[string]int64{"zerodha:main": 7},
		Holdings: map[PosKey]ExistingPos{
			{7, 1, 0}:  {HoldingID: 11, Qty: dec("10"), AvgCost: dec("100.004")},
			{7, 2, 0}:  {HoldingID: 12, Qty: dec("10"), AvgCost: dec("50")},
			{7, 99, 0}: {HoldingID: 13, Qty: dec("4"), AvgCost: dec("10")}, // sold since → missing
		},
		KnownTxnIDs:  map[int64]map[string]bool{7: {"a": true}},
		HoldingNames: map[int64]string{13: "OLD CO"},
	}
	MarkPreview(&p, in)
	want := []string{"duplicate", "changed", "new", "unmatched", "new"}
	for i, w := range want {
		if p.Rows[i].Status != w {
			t.Errorf("row %d status %s, want %s", i+1, p.Rows[i].Status, w)
		}
	}
	if !p.Rows[2].CostUnknown || p.Rows[4].Mode != "txns" || p.Rows[4].NewTxns != 1 {
		t.Errorf("flags: %+v / %+v", p.Rows[2], p.Rows[4])
	}
	if len(p.Missing) != 1 || p.Missing[0].Name != "OLD CO" || p.Counts["missing"] != 1 {
		t.Errorf("missing = %+v", p.Missing)
	}
	// avg cost selection
	r := p.Rows[2]
	r.Price = decp("77")
	eqDec(t, "fallback price", ImportAvgCost(r, nil), "77")
	eqDec(t, "override", ImportAvgCost(r, decp("70")), "70")
	r.CostTotal = decp("300")
	eqDec(t, "cost total", ImportAvgCost(r, nil), "60")
}

func TestGrossPrefersAmount(t *testing.T) {
	// SIP: 4999.75 net at NAV 70.4903 → 70.928 units (rounded); cost must stay 4999.75 + 0.25 stamp = 5000
	r, err := Recompute([]Txn{{ID: 1, Date: d("2024-01-05"), Kind: "sip", Qty: dec("70.928"), Price: decp("70.4903"), Amount: decp("4999.75"), Charges: dec("0.25")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	eqDec(t, "invested", r.Invested, "5000")
}
