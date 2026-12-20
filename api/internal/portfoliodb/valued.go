package portfoliodb

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/portfolio"
)

// HoldingView is one valued holding as the API returns it.
type HoldingView struct {
	ID              int64            `json:"id"`
	AccountID       int64            `json:"accountId"`
	AccountLabel    string           `json:"accountLabel"`
	AccountProvider string           `json:"accountProvider"`
	AssetType       string           `json:"assetType"` // stock | etf | sgb | reit | invit | mf
	AssetClass      string           `json:"assetClass"`
	InstrumentID    *int64           `json:"instrumentId"`
	SchemeCode      *int32           `json:"schemeCode"`
	Symbol          *string          `json:"symbol"`
	Name            string           `json:"name"`
	ISIN            *string          `json:"isin"`
	Sector          *string          `json:"sector"`
	McapBucket      *string          `json:"mcapBucket"`
	Qty             decimal.Decimal  `json:"qty"`
	AvgCost         decimal.Decimal  `json:"avgCost"`
	LTP             *decimal.Decimal `json:"ltp"`
	PriceAsOf       *time.Time       `json:"priceAsOf"`
	PriceSource     string           `json:"priceSource"`
	portfolio.Metrics
	Weight       decimal.Decimal `json:"weight"`
	RealisedPnL  decimal.Decimal `json:"realisedPnl"`
	EntryMode    string          `json:"entryMode"`
	AsOf         string          `json:"asOf"`
	TxnCount     int32           `json:"txnCount"`
	XIRR         *float64        `json:"xirr"` // annualised, 0.12 = 12%
	XIRRHint     string          `json:"xirrHint,omitempty"`
	EquityTaxed  bool            `json:"equityTaxed"`
	MF           *MFInfo         `json:"mf,omitempty"`

	flows []portfolio.Flow
}

type MFInfo struct {
	AMC          *string          `json:"amc"`
	Category     *string          `json:"category"`
	Plan         *string          `json:"plan"`
	OptionType   *string          `json:"optionType"`
	ExpenseRatio *decimal.Decimal `json:"expenseRatio"`
	NAVDate      *string          `json:"navDate"`
}

const QuickXIRRHint = "Add buy dates to see XIRR"

type posKey struct {
	acc    int64
	instr  int64
	scheme int32
}

func keyOf(acc int64, instr *int64, scheme *int32) posKey {
	k := posKey{acc: acc}
	if instr != nil {
		k.instr = *instr
	}
	if scheme != nil {
		k.scheme = *scheme
	}
	return k
}

// FlowFromTxn converts a stored transaction into its cash flow (nil for non-cash rows).
func FlowFromTxn(date time.Time, kind string, qty decimal.Decimal, price, amount *decimal.Decimal, charges decimal.Decimal) *portfolio.Flow {
	t := portfolio.Txn{Date: date, Kind: kind, Qty: qty, Price: price, Amount: amount, Charges: charges}
	switch {
	case portfolio.BuyKinds[kind]:
		return &portfolio.Flow{Date: date, Amount: -t.Gross().Add(charges).InexactFloat64()}
	case portfolio.SellKinds[kind]:
		return &portfolio.Flow{Date: date, Amount: t.Gross().Sub(charges).InexactFloat64()}
	case kind == "dividend":
		return &portfolio.Flow{Date: date, Amount: t.Gross().InexactFloat64()}
	}
	return nil
}

// LoadHoldings values all of the user's open holdings (qty > 0) and computes per-holding XIRR and weight.
func LoadHoldings(ctx context.Context, q *db.Queries, userID uuid.UUID, loc *time.Location) ([]HoldingView, error) {
	rows, err := q.ListHoldingsValued(ctx, userID)
	if err != nil {
		return nil, err
	}
	txns, err := q.ListUserFlowTxns(ctx, userID)
	if err != nil {
		return nil, err
	}
	flows := map[posKey][]portfolio.Flow{}
	for _, t := range txns {
		if f := FlowFromTxn(FromDate(t.TxnDate), t.Kind, t.Qty, pd(t.Price), pd(t.Amount), t.Charges); f != nil {
			k := keyOf(t.AccountID, t.InstrumentID, t.SchemeCode)
			flows[k] = append(flows[k], *f)
		}
	}
	today := Today(loc)
	out := make([]HoldingView, 0, len(rows))
	total := decimal.Zero
	for _, r := range rows {
		if !r.Qty.IsPositive() {
			continue
		}
		v := HoldingView{
			ID: r.ID, AccountID: r.AccountID, AccountLabel: r.AccountLabel, AccountProvider: r.AccountProvider,
			InstrumentID: r.InstrumentID, SchemeCode: r.SchemeCode, Qty: r.Qty, AvgCost: r.AvgCost,
			RealisedPnL: r.RealisedPnl, EntryMode: r.EntryMode, TxnCount: r.TxnCount,
		}
		if r.AsOf.Valid {
			v.AsOf = r.AsOf.Time.Format("2006-01-02")
		}
		var price portfolio.Price
		if r.InstrumentID != nil {
			v.AssetType = deref(r.InstrumentKind, "stock")
			v.Symbol, v.ISIN, v.Sector, v.McapBucket = r.NseSymbol, r.Isin, r.Sector, r.McapBucket
			v.Name = deref(r.InstrumentName, "")
			v.AssetClass = instrumentAssetClass(v.AssetType, v.Name)
			v.EquityTaxed = v.AssetClass == "equity"
			in := portfolio.PriceInputs{QuoteLTP: pd(r.QuoteLtp), QuoteChange: pd(r.QuoteChange), QuotePrev: pd(r.QuotePrev),
				Close: pd(r.ClosePrice), ClosePrev: pd(r.ClosePrev)}
			if r.QuotedAt.Valid {
				t := r.QuotedAt.Time
				in.QuotedAt = &t
			}
			if r.CloseDate.Valid {
				t := FromDate(r.CloseDate)
				in.CloseDate = &t
			}
			price = portfolio.ResolveStockPrice(in, loc)
		} else {
			v.AssetType = "mf"
			v.Name = deref(r.SchemeName, "")
			v.ISIN = r.IsinGrowth
			cat := deref(r.Category, "")
			v.AssetClass = portfolio.MFAssetClass(cat, v.Name)
			v.EquityTaxed = portfolio.MFIsEquityTaxed(cat, v.Name)
			mi := &MFInfo{AMC: r.Amc, Category: r.Category, Plan: r.Plan, OptionType: r.OptionType, ExpenseRatio: pd(r.ExpenseRatio)}
			var navDate *time.Time
			if r.LatestNavDate.Valid {
				s := r.LatestNavDate.Time.Format("2006-01-02")
				mi.NAVDate = &s
				t := FromDate(r.LatestNavDate)
				navDate = &t
			}
			v.MF = mi
			price = portfolio.ResolveNAV(pd(r.LatestNav), navDate, pd(r.PrevNav))
		}
		v.LTP, v.PriceAsOf, v.PriceSource = price.Value, price.AsOf, price.Source
		v.Metrics = portfolio.ComputeMetrics(r.Qty, r.AvgCost, price)
		if r.TxnCount > 0 {
			fs := append([]portfolio.Flow(nil), flows[keyOf(r.AccountID, r.InstrumentID, r.SchemeCode)]...)
			v.flows = fs
			if !v.PriceMissing {
				fs = append(fs, portfolio.Flow{Date: today, Amount: v.Value.InexactFloat64()})
				if x, err := portfolio.XIRR(fs); err == nil {
					x = round4(x)
					v.XIRR = &x
				}
			}
		} else {
			v.XIRRHint = QuickXIRRHint
		}
		total = total.Add(v.Value)
		out = append(out, v)
	}
	for i := range out {
		out[i].Weight = portfolio.Weight(out[i].Value, total)
	}
	return out, nil
}

func round4(x float64) float64 { return float64(int64(x*1e6+copysign(0.5, x))) / 1e6 }

func copysign(a, b float64) float64 {
	if b < 0 {
		return -a
	}
	return a
}

func deref(s *string, def string) string {
	if s == nil {
		return def
	}
	return *s
}

func instrumentAssetClass(kind, name string) string {
	n := strings.ToLower(name)
	switch kind {
	case "sgb":
		return "gold"
	case "reit", "invit":
		return "real_estate"
	case "etf":
		switch {
		case strings.Contains(n, "gold"):
			return "gold"
		case strings.Contains(n, "silver"):
			return "silver"
		case strings.Contains(n, "liquid") || strings.Contains(n, "gilt") || strings.Contains(n, "bond") ||
			strings.Contains(n, "g-sec") || strings.Contains(n, "sdl"):
			return "debt"
		}
	}
	return "equity"
}

// ---------- other assets ----------

type AssetView struct {
	ID            int64            `json:"id"`
	Kind          string           `json:"kind"`
	Label         string           `json:"label"`
	Qty           *decimal.Decimal `json:"qty"`
	Purity        *string          `json:"purity"`
	EnteredValue  *decimal.Decimal `json:"enteredValue"`
	AsOf          string           `json:"asOf"`
	Meta          map[string]any   `json:"meta"`
	portfolio.ManualValue
}

// MetalRates loads the latest IBJA (else MCX/manual) rate per metal as ₹/gram.
func MetalRates(ctx context.Context, q *db.Queries) (portfolio.MetalRates, map[string]string, error) {
	rows, err := q.LatestMetalRates(ctx)
	if err != nil {
		return nil, nil, err
	}
	rates := portfolio.MetalRates{}
	dates := map[string]string{}
	for _, r := range rows {
		rates[r.Metal] = portfolio.RatePerGram(r.RateInr, r.Unit).Round(2)
		dates[r.Metal] = r.RateDate.Time.Format("2006-01-02")
	}
	return rates, dates, nil
}

func LoadAssets(ctx context.Context, q *db.Queries, userID uuid.UUID, loc *time.Location) ([]AssetView, error) {
	rows, err := q.ListAssets(ctx, userID)
	if err != nil {
		return nil, err
	}
	rates, _, err := MetalRates(ctx, q)
	if err != nil {
		return nil, err
	}
	today := Today(loc)
	out := make([]AssetView, 0, len(rows))
	for _, a := range rows {
		out = append(out, ValueAsset(a, rates, today))
	}
	return out, nil
}

func ValueAsset(a db.AssetManual, rates portfolio.MetalRates, today time.Time) AssetView {
	meta := map[string]any{}
	_ = json.Unmarshal(a.Meta, &meta)
	mv := portfolio.ValueManual(portfolio.ManualAsset{
		Kind: a.Kind, Qty: pd(a.Qty), Purity: a.Purity, Invested: pd(a.Invested), Value: pd(a.Value),
		AsOf: FromDate(a.AsOf), Meta: meta,
	}, rates, today)
	return AssetView{ID: a.ID, Kind: a.Kind, Label: a.Label, Qty: pd(a.Qty), Purity: a.Purity, EnteredValue: pd(a.Value),
		AsOf: a.AsOf.Time.Format("2006-01-02"), Meta: meta, ManualValue: mv}
}

// ---------- overview ----------

type Totals struct {
	Invested     decimal.Decimal  `json:"invested"`
	Value        decimal.Decimal  `json:"value"`
	PnL          decimal.Decimal  `json:"pnl"`
	PnLPct       *decimal.Decimal `json:"pnlPct"`
	DayChange    decimal.Decimal  `json:"dayChange"`
	DayChangePct *decimal.Decimal `json:"dayChangePct"`
	Realised     decimal.Decimal  `json:"realisedPnl"`
	Unrealised   decimal.Decimal  `json:"unrealisedPnl"`
}

type Overview struct {
	AsOf       string                       `json:"asOf"`
	Totals     Totals                       `json:"totals"`
	ByType     map[string]Totals            `json:"byType"` // stocks | mf | other
	XIRR       *float64                     `json:"xirr"`
	XIRRCover  decimal.Decimal              `json:"xirrCoveragePct"` // % of value with dated transactions
	XIRRNote   string                       `json:"xirrNote,omitempty"`
	Allocation map[string][]portfolio.Slice `json:"allocation"`
	Benchmark  *BenchmarkView               `json:"benchmark"`
	Counts     map[string]int               `json:"counts"`
	Movers     []HoldingView                `json:"movers"` // top 5 by |day change|
}

type BenchmarkView struct {
	Index          string          `json:"index"`
	Since          string          `json:"since"`
	Invested       decimal.Decimal `json:"invested"`     // net cash put in (txn-backed holdings)
	PortfolioValue decimal.Decimal `json:"portfolioValue"` // current value of txn-backed holdings + cash taken out
	PortfolioXIRR  *float64        `json:"portfolioXirr"`
	IndexValue     decimal.Decimal `json:"indexValue"`
	IndexXIRR      *float64        `json:"indexXirr"`
}

var classLabels = map[string]string{"equity": "Equity", "debt": "Debt", "hybrid": "Hybrid", "gold": "Gold",
	"silver": "Silver", "real_estate": "Real estate", "cash": "Cash", "other": "Other"}
var mcapLabels = map[string]string{"large": "Large cap", "mid": "Mid cap", "small": "Small cap", "micro": "Micro cap", "unknown": "Unknown"}

// BuildOverview aggregates valued holdings + other assets into totals, allocation, XIRR and benchmark.
func BuildOverview(ctx context.Context, q *db.Queries, userID uuid.UUID, loc *time.Location) (*Overview, error) {
	hs, err := LoadHoldings(ctx, q, userID, loc)
	if err != nil {
		return nil, err
	}
	assets, err := LoadAssets(ctx, q, userID, loc)
	if err != nil {
		return nil, err
	}
	today := Today(loc)
	ov := &Overview{AsOf: today.Format("2006-01-02"), ByType: map[string]Totals{}, Allocation: map[string][]portfolio.Slice{},
		Counts: map[string]int{}}

	add := func(t *Totals, invested, value decimal.Decimal, day *decimal.Decimal) {
		t.Invested = t.Invested.Add(invested)
		t.Value = t.Value.Add(value)
		if day != nil {
			t.DayChange = t.DayChange.Add(*day)
		}
	}
	byClass := map[string]decimal.Decimal{}
	bySector := map[string]decimal.Decimal{}
	byMcap := map[string]decimal.Decimal{}
	byHolding := map[string]decimal.Decimal{}
	holdingLabels := map[string]string{}
	var allFlows []portfolio.Flow
	txnValue := decimal.Zero
	realised := decimal.Zero

	for _, h := range hs {
		typ := "stocks"
		if h.AssetType == "mf" {
			typ = "mf"
			ov.Counts["mf"]++
		} else {
			ov.Counts["stocks"]++
		}
		t := ov.ByType[typ]
		add(&t, h.Invested, h.Value, h.DayChange)
		t.Realised = t.Realised.Add(h.RealisedPnL)
		ov.ByType[typ] = t
		add(&ov.Totals, h.Invested, h.Value, h.DayChange)
		realised = realised.Add(h.RealisedPnL)
		byClass[h.AssetClass] = byClass[h.AssetClass].Add(h.Value)
		if h.AssetType == "stock" {
			sec := deref(h.Sector, "Unknown")
			bySector[sec] = bySector[sec].Add(h.Value)
			mc := deref(h.McapBucket, "unknown")
			byMcap[mc] = byMcap[mc].Add(h.Value)
		}
		key := h.Name
		if h.Symbol != nil {
			key = *h.Symbol
		}
		byHolding[key] = byHolding[key].Add(h.Value)
		holdingLabels[key] = key
		if h.TxnCount > 0 && !h.PriceMissing {
			allFlows = append(allFlows, h.flows...)
			txnValue = txnValue.Add(h.Value)
		}
	}
	// Realised P&L of fully closed positions (holding qty 0) + their flows still count towards XIRR.
	closed, err := closedPositions(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	for _, c := range closed {
		realised = realised.Add(c)
	}
	closedFlows, err := closedFlows(ctx, q, userID, hs)
	if err != nil {
		return nil, err
	}
	allFlows = append(allFlows, closedFlows...)

	for _, a := range assets {
		ov.Counts["assets"]++
		t := ov.ByType["other"]
		add(&t, a.ManualValue.Invested, a.ManualValue.Value, nil)
		ov.ByType["other"] = t
		add(&ov.Totals, a.ManualValue.Invested, a.ManualValue.Value, nil)
		byClass[a.AssetClass] = byClass[a.AssetClass].Add(a.ManualValue.Value)
		key := "asset:" + a.Label
		byHolding[key] = byHolding[key].Add(a.ManualValue.Value)
		holdingLabels[key] = a.Label
	}

	finish := func(t *Totals) {
		t.Invested, t.Value, t.DayChange = t.Invested.Round(2), t.Value.Round(2), t.DayChange.Round(2)
		t.PnL = t.Value.Sub(t.Invested)
		t.Unrealised = t.PnL
		if t.Invested.IsPositive() {
			p := t.PnL.Div(t.Invested).Mul(decimal.NewFromInt(100)).Round(2)
			t.PnLPct = &p
		}
		prev := t.Value.Sub(t.DayChange)
		if !t.DayChange.IsZero() && prev.IsPositive() {
			p := t.DayChange.Div(prev).Mul(decimal.NewFromInt(100)).Round(2)
			t.DayChangePct = &p
		}
	}
	ov.Totals.Realised = realised.Round(2)
	finish(&ov.Totals)
	for k, t := range ov.ByType {
		finish(&t)
		ov.ByType[k] = t
	}

	ov.Allocation["assetClass"] = portfolio.Allocation(byClass, classLabels, 0)
	ov.Allocation["sector"] = portfolio.Allocation(bySector, nil, 10)
	ov.Allocation["mcap"] = portfolio.Allocation(byMcap, mcapLabels, 0)
	ov.Allocation["holding"] = portfolio.Allocation(byHolding, holdingLabels, 10)

	if ov.Totals.Value.IsPositive() {
		ov.XIRRCover = portfolio.Weight(txnValue, ov.Totals.Value)
	}
	if len(allFlows) > 0 {
		fs := append(append([]portfolio.Flow(nil), allFlows...), portfolio.Flow{Date: today, Amount: txnValue.InexactFloat64()})
		if x, err := portfolio.XIRR(fs); err == nil {
			x = round4(x)
			ov.XIRR = &x
		}
		if ov.XIRRCover.LessThan(decimal.NewFromInt(100)) {
			ov.XIRRNote = "XIRR covers holdings with dated transactions only. " + QuickXIRRHint + " for the rest."
		}
		ov.Benchmark, err = benchmark(ctx, q, allFlows, txnValue, ov.XIRR, today)
		if err != nil {
			return nil, err
		}
	} else if len(hs) > 0 {
		ov.XIRRNote = QuickXIRRHint
	}

	// Movers: biggest absolute day change.
	movers := make([]HoldingView, 0, len(hs))
	for _, h := range hs {
		if h.DayChange != nil && !h.DayChange.IsZero() {
			movers = append(movers, h)
		}
	}
	sortByAbsDay(movers)
	if len(movers) > 5 {
		movers = movers[:5]
	}
	ov.Movers = movers
	return ov, nil
}

func sortByAbsDay(hs []HoldingView) {
	for i := 1; i < len(hs); i++ {
		for j := i; j > 0 && hs[j].DayChange.Abs().GreaterThan(hs[j-1].DayChange.Abs()); j-- {
			hs[j], hs[j-1] = hs[j-1], hs[j]
		}
	}
}

// closedPositions returns realised P&L of holdings whose qty is 0 (fully sold, kept for history).
func closedPositions(ctx context.Context, q *db.Queries, userID uuid.UUID) ([]decimal.Decimal, error) {
	rows, err := q.ListHoldingsValued(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []decimal.Decimal
	for _, r := range rows {
		if r.Qty.IsZero() && !r.RealisedPnl.IsZero() {
			out = append(out, r.RealisedPnl)
		}
	}
	return out, nil
}

// closedFlows returns the cash flows of positions with transactions but no open holding.
func closedFlows(ctx context.Context, q *db.Queries, userID uuid.UUID, open []HoldingView) ([]portfolio.Flow, error) {
	openKeys := map[posKey]bool{}
	for _, h := range open {
		openKeys[keyOf(h.AccountID, h.InstrumentID, h.SchemeCode)] = true
	}
	txns, err := q.ListUserFlowTxns(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []portfolio.Flow
	for _, t := range txns {
		if openKeys[keyOf(t.AccountID, t.InstrumentID, t.SchemeCode)] {
			continue
		}
		if f := FlowFromTxn(FromDate(t.TxnDate), t.Kind, t.Qty, pd(t.Price), pd(t.Amount), t.Charges); f != nil {
			out = append(out, *f)
		}
	}
	return out, nil
}

// BenchmarkIndexCodes: the Nifty 50 code as Phase 1 may store it.
var BenchmarkIndexCodes = []string{"NIFTY50", "NIFTY 50", "NIFTY_50", "^NSEI"}

func benchmark(ctx context.Context, q *db.Queries, flows []portfolio.Flow, value decimal.Decimal, pxirr *float64, today time.Time) (*BenchmarkView, error) {
	codes, err := q.IndexCodes(ctx, BenchmarkIndexCodes)
	if err != nil || len(codes) == 0 {
		return nil, err
	}
	first := today
	invested := 0.0
	for _, f := range flows {
		if f.Date.Before(first) {
			first = f.Date
		}
		invested -= f.Amount
	}
	rows, err := q.IndexSeries(ctx, db.IndexSeriesParams{IndexCode: codes[0], TradeDate: Date(first.AddDate(0, 0, -10))})
	if err != nil {
		return nil, err
	}
	series := make([]portfolio.IndexPoint, len(rows))
	for i, r := range rows {
		series[i] = portfolio.IndexPoint{Date: FromDate(r.TradeDate), Close: r.Close}
	}
	b := portfolio.Benchmark(flows, series, today)
	if b == nil {
		return nil, nil
	}
	return &BenchmarkView{Index: "NIFTY 50", Since: first.Format("2006-01-02"), Invested: decimal.NewFromFloat(invested).Round(2),
		PortfolioValue: value.Round(2), PortfolioXIRR: pxirr, IndexValue: b.Value, IndexXIRR: roundPtr(b.XIRR)}, nil
}

func roundPtr(x *float64) *float64 {
	if x == nil {
		return nil
	}
	v := round4(*x)
	return &v
}
