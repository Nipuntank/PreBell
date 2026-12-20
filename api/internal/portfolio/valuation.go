package portfolio

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// ---------- prices ----------

// PriceInputs are the raw market rows for one exchange instrument.
type PriceInputs struct {
	QuoteLTP       *decimal.Decimal
	QuoteChange    *decimal.Decimal
	QuotePrev      *decimal.Decimal
	QuotedAt       *time.Time
	CloseDate      *time.Time // latest price_daily.trade_date
	Close          *decimal.Decimal
	ClosePrev      *decimal.Decimal // price_daily.prev_close of that row
}

// Price is the resolved current price of a holding.
type Price struct {
	Value     *decimal.Decimal // nil = no price known
	DayChange *decimal.Decimal // per unit
	AsOf      *time.Time
	Source    string // quote | close | nav | none
}

// ResolveStockPrice: the live quote when it is at least as recent as the last bhavcopy close, else the close.
func ResolveStockPrice(p PriceInputs, loc *time.Location) Price {
	useQuote := p.QuoteLTP != nil && p.QuotedAt != nil
	if useQuote && p.CloseDate != nil && p.Close != nil {
		qd := dateOnly(p.QuotedAt.In(loc))
		useQuote = !qd.Before(dateOnly(*p.CloseDate))
	}
	if useQuote {
		pr := Price{Value: p.QuoteLTP, AsOf: p.QuotedAt, Source: "quote"}
		switch {
		case p.QuoteChange != nil:
			pr.DayChange = p.QuoteChange
		case p.QuotePrev != nil:
			d := p.QuoteLTP.Sub(*p.QuotePrev)
			pr.DayChange = &d
		}
		return pr
	}
	if p.Close != nil {
		pr := Price{Value: p.Close, AsOf: p.CloseDate, Source: "close"}
		if p.ClosePrev != nil {
			d := p.Close.Sub(*p.ClosePrev)
			pr.DayChange = &d
		}
		return pr
	}
	return Price{Source: "none"}
}

// ResolveNAV: latest NAV with the change from the previous NAV when known.
func ResolveNAV(nav *decimal.Decimal, navDate *time.Time, prevNav *decimal.Decimal) Price {
	if nav == nil {
		return Price{Source: "none"}
	}
	pr := Price{Value: nav, AsOf: navDate, Source: "nav"}
	if prevNav != nil {
		d := nav.Sub(*prevNav)
		pr.DayChange = &d
	}
	return pr
}

func dateOnly(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }

// ---------- per-holding metrics ----------

type Metrics struct {
	Invested     decimal.Decimal  `json:"invested"`
	Value        decimal.Decimal  `json:"value"` // falls back to invested when no price
	PnL          decimal.Decimal  `json:"pnl"`
	PnLPct       *decimal.Decimal `json:"pnlPct"`
	DayChange    *decimal.Decimal `json:"dayChange"`    // ₹ for the whole holding
	DayChangePct *decimal.Decimal `json:"dayChangePct"` // %
	PriceMissing bool             `json:"priceMissing"`
}

func ComputeMetrics(qty, avgCost decimal.Decimal, p Price) Metrics {
	m := Metrics{Invested: qty.Mul(avgCost).Round(2)}
	if p.Value == nil {
		m.Value = m.Invested
		m.PriceMissing = true
		return m
	}
	m.Value = qty.Mul(*p.Value).Round(2)
	m.PnL = m.Value.Sub(m.Invested)
	if m.Invested.IsPositive() {
		pct := m.PnL.Div(m.Invested).Mul(decimal.NewFromInt(100)).Round(2)
		m.PnLPct = &pct
	}
	if p.DayChange != nil {
		dc := qty.Mul(*p.DayChange).Round(2)
		m.DayChange = &dc
		prev := p.Value.Sub(*p.DayChange)
		if prev.IsPositive() {
			pct := p.DayChange.Div(prev).Mul(decimal.NewFromInt(100)).Round(2)
			m.DayChangePct = &pct
		}
	}
	return m
}

// ---------- tax term ----------

// TaxTerm for a lot on asOf: equity (stocks, equity ETFs, equity-oriented MFs) is long-term when held
// more than 12 months. Other assets (debt MFs bought after 1 Apr 2023 etc.) are taxed at slab → "slab".
func TaxTerm(buyDate, asOf time.Time, equity bool) string {
	if !equity {
		return "slab"
	}
	if asOf.After(buyDate.AddDate(1, 0, 0)) {
		return "long"
	}
	return "short"
}

// LongTermFrom is the first date the lot becomes long-term (equity).
func LongTermFrom(buyDate time.Time) time.Time { return buyDate.AddDate(1, 0, 1) }

// ---------- classification ----------

var equityMFHints = []string{"equity scheme", "elss", "aggressive hybrid", "arbitrage", "equity savings",
	"balanced advantage", "dynamic asset allocation"}

// MFAssetClass maps an AMFI category (+ name for index funds / FoFs) to equity|debt|hybrid|gold|other.
func MFAssetClass(category, name string) string {
	c, n := strings.ToLower(category), strings.ToLower(name)
	switch {
	case strings.Contains(c, "gold") || strings.Contains(n, "gold"):
		return "gold"
	case strings.Contains(c, "silver") || strings.Contains(n, "silver"):
		return "silver"
	case strings.HasPrefix(c, "equity scheme") || strings.Contains(c, "elss"):
		return "equity"
	case strings.HasPrefix(c, "debt scheme"):
		return "debt"
	case strings.HasPrefix(c, "hybrid scheme"):
		return "hybrid"
	case strings.Contains(c, "index") || strings.Contains(c, "etf") || strings.Contains(c, "fof"):
		for _, d := range []string{"gilt", "sdl", "bond", "g-sec", "gsec", "debt", "liquid", "crisil", "money market", "psu"} {
			if strings.Contains(n, d) {
				return "debt"
			}
		}
		return "equity"
	case strings.Contains(c, "solution oriented"):
		return "hybrid"
	}
	return "other"
}

// MFIsEquityTaxed: equity-oriented for capital-gains purposes (≥65% domestic equity).
func MFIsEquityTaxed(category, name string) bool {
	c := strings.ToLower(category)
	for _, h := range equityMFHints {
		if strings.Contains(c, h) {
			return true
		}
	}
	return MFAssetClass(category, name) == "equity"
}

// ---------- other assets ----------

// MetalRates: ₹ per gram by asset key (gold_999, gold_995, gold_916, silver_999).
type MetalRates map[string]decimal.Decimal

// RatePerGram converts an IBJA row (₹ per 10g or per kg) to ₹ per gram.
func RatePerGram(rate decimal.Decimal, unit string) decimal.Decimal {
	switch unit {
	case "10g":
		return rate.Div(decimal.NewFromInt(10))
	case "1kg":
		return rate.Div(decimal.NewFromInt(1000))
	}
	return rate
}

type ManualAsset struct {
	Kind     string
	Qty      *decimal.Decimal
	Purity   *string
	Invested *decimal.Decimal
	Value    *decimal.Decimal
	AsOf     time.Time
	Meta     map[string]any
}

type ManualValue struct {
	Value      decimal.Decimal  `json:"value"`
	Invested   decimal.Decimal  `json:"invested"`
	PnL        decimal.Decimal  `json:"pnl"`
	PnLPct     *decimal.Decimal `json:"pnlPct"`
	Method     string           `json:"method"` // ibja_rate | fd_compound | entered | invested
	RatePerG   *decimal.Decimal `json:"ratePerGram,omitempty"`
	AssetClass string           `json:"assetClass"`
}

// ValueManual values an asset_manual row. Physical gold/silver and SGB use the latest IBJA rate × grams
// (SGB: 1 unit = 1 g of 999 gold); FD compounds quarterly from meta.rate/meta.start_date up to maturity;
// everything else uses the entered value (or invested when no value).
func ValueManual(a ManualAsset, rates MetalRates, today time.Time) ManualValue {
	mv := ManualValue{AssetClass: ManualAssetClass(a.Kind)}
	if a.Invested != nil {
		mv.Invested = *a.Invested
	}
	metalKey := ""
	switch a.Kind {
	case "physical_gold":
		p := "999"
		if a.Purity != nil && *a.Purity != "" {
			p = *a.Purity
		}
		metalKey = "gold_" + p
	case "physical_silver":
		metalKey = "silver_999"
	case "sgb":
		metalKey = "gold_999"
	}
	switch {
	case metalKey != "" && a.Qty != nil:
		if r, ok := rates[metalKey]; ok {
			rr := r
			mv.RatePerG = &rr
			mv.Value = a.Qty.Mul(r).Round(2)
			mv.Method = "ibja_rate"
		} else if a.Value != nil {
			mv.Value, mv.Method = *a.Value, "entered"
		} else {
			mv.Value, mv.Method = mv.Invested, "invested"
		}
	case a.Kind == "fd" && a.Invested != nil && metaNum(a.Meta, "rate") > 0 && metaDate(a.Meta, "start_date") != nil:
		start := *metaDate(a.Meta, "start_date")
		end := today
		if m := metaDate(a.Meta, "maturity_date"); m != nil && m.Before(end) {
			end = *m
		}
		years := math.Max(0, end.Sub(start).Hours()/24/365)
		f := math.Pow(1+metaNum(a.Meta, "rate")/100/4, 4*years)
		mv.Value = a.Invested.Mul(decimal.NewFromFloat(f)).Round(2)
		mv.Method = "fd_compound"
	case a.Value != nil:
		mv.Value, mv.Method = *a.Value, "entered"
	default:
		mv.Value, mv.Method = mv.Invested, "invested"
	}
	mv.PnL = mv.Value.Sub(mv.Invested)
	if mv.Invested.IsPositive() {
		pct := mv.PnL.Div(mv.Invested).Mul(decimal.NewFromInt(100)).Round(2)
		mv.PnLPct = &pct
	}
	return mv
}

func ManualAssetClass(kind string) string {
	switch kind {
	case "physical_gold", "sgb":
		return "gold"
	case "physical_silver":
		return "silver"
	case "fd", "ppf", "epf":
		return "debt"
	case "nps":
		return "hybrid"
	case "property":
		return "real_estate"
	case "cash":
		return "cash"
	}
	return "other"
}

func metaNum(m map[string]any, k string) float64 {
	switch v := m[k].(type) {
	case float64:
		return v
	case string:
		d, err := decimal.NewFromString(v)
		if err == nil {
			return d.InexactFloat64()
		}
	}
	return 0
}

func metaDate(m map[string]any, k string) *time.Time {
	s, ok := m[k].(string)
	if !ok {
		return nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil
	}
	return &t
}

// ---------- allocation ----------

type Slice struct {
	Key   string          `json:"key"`
	Label string          `json:"label"`
	Value decimal.Decimal `json:"value"`
	Pct   decimal.Decimal `json:"pct"`
}

// Allocation groups values by key and returns slices sorted by value (desc) with % of total.
// When topN > 0, smaller slices are merged into "Others".
func Allocation(items map[string]decimal.Decimal, labels map[string]string, topN int) []Slice {
	total := decimal.Zero
	for _, v := range items {
		total = total.Add(v)
	}
	out := make([]Slice, 0, len(items))
	for k, v := range items {
		if v.IsZero() {
			continue
		}
		l := labels[k]
		if l == "" {
			l = k
		}
		out = append(out, Slice{Key: k, Label: l, Value: v.Round(2)})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Value.Equal(out[j].Value) {
			return out[i].Value.GreaterThan(out[j].Value)
		}
		return out[i].Key < out[j].Key
	})
	if topN > 0 && len(out) > topN {
		rest := decimal.Zero
		for _, s := range out[topN:] {
			rest = rest.Add(s.Value)
		}
		out = append(out[:topN], Slice{Key: "others", Label: "Others", Value: rest})
	}
	if total.IsPositive() {
		for i := range out {
			out[i].Pct = out[i].Value.Div(total).Mul(decimal.NewFromInt(100)).Round(2)
		}
	}
	return out
}

// Weight returns v as % of total (0 when total is 0).
func Weight(v, total decimal.Decimal) decimal.Decimal {
	if !total.IsPositive() {
		return decimal.Zero
	}
	return v.Div(total).Mul(decimal.NewFromInt(100)).Round(2)
}
