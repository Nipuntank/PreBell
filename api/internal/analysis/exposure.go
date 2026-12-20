package analysis

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// FundHolding is one line of a fund's monthly portfolio (mf_holding).
type FundHolding struct {
	InstrumentID int64   `json:"instrumentId,omitempty"` // 0 when the ISIN did not map
	Symbol       string  `json:"symbol,omitempty"`
	Name         string  `json:"name"`
	ISIN         string  `json:"isin,omitempty"`
	WeightPct    float64 `json:"weightPct"`
	AssetType    string  `json:"assetType"` // equity | debt | cash | other
	Sector       string  `json:"sector,omitempty"`
	Mcap         string  `json:"mcap,omitempty"` // large | mid | small | micro | ""
}

// Key identifies the same security across funds and direct holdings.
func (h FundHolding) Key() string {
	switch {
	case h.InstrumentID != 0:
		return "i:" + strconv.FormatInt(h.InstrumentID, 10)
	case h.ISIN != "":
		return "isin:" + strings.ToUpper(h.ISIN)
	}
	return "n:" + strings.ToLower(strings.TrimSpace(h.Name))
}

// Position is one valued holding of the user (a stock/ETF, or a fund with its look-through lines).
type Position struct {
	Name          string        `json:"name"`
	Symbol        string        `json:"symbol,omitempty"`
	InstrumentID  int64         `json:"instrumentId,omitempty"`
	SchemeCode    int32         `json:"schemeCode,omitempty"`
	ISIN          string        `json:"isin,omitempty"`
	Value         float64       `json:"value"`
	AssetClass    string        `json:"assetClass"` // equity | debt | gold | hybrid | ...
	AssetType     string        `json:"assetType"`  // stock | etf | mf | ...
	Sector        string        `json:"sector,omitempty"`
	Mcap          string        `json:"mcap,omitempty"`
	IsFund        bool          `json:"isFund"`
	Holdings      []FundHolding `json:"-"`
	PortfolioAsOf string        `json:"portfolioAsOf,omitempty"` // month of the fund's disclosure
}

// ExposureSource is how much of one stock comes from one holding.
type ExposureSource struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

type ExposureRow struct {
	Key          string           `json:"key"`
	Name         string           `json:"name"`
	Symbol       string           `json:"symbol,omitempty"`
	InstrumentID int64            `json:"instrumentId,omitempty"`
	Sector       string           `json:"sector"`
	Mcap         string           `json:"mcap"`
	Direct       float64          `json:"direct"`
	ViaFunds     float64          `json:"viaFunds"`
	Total        float64          `json:"total"`
	Pct          float64          `json:"pct"` // of total portfolio (market holdings)
	Sources      []ExposureSource `json:"sources"`
}

type Bucket struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Pct   float64 `json:"pct"`
}

type Exposure struct {
	Total         float64       `json:"total"`         // all market holdings (stocks, ETFs, funds)
	EquityTotal   float64       `json:"equityTotal"`   // equity seen through funds + direct equity
	FundValue     float64       `json:"fundValue"`     // value of mutual funds
	LookedThrough float64       `json:"lookedThrough"` // fund value whose portfolio is known
	CoveragePct   float64       `json:"coveragePct"`   // lookedThrough / fundValue
	Stocks        []ExposureRow `json:"stocks"`
	Sectors       []Bucket      `json:"sectors"`
	Mcap          []Bucket      `json:"mcap"`
	AssetTypes    []Bucket      `json:"assetTypes"`
	MissingFunds  []string      `json:"missingFunds"` // funds with no portfolio data (counted as "Unknown")
}

const (
	unknownSector = "Unknown"
	fundsNoData   = "Funds (no portfolio data)"
)

var mcapLabel = map[string]string{"large": "Large cap", "mid": "Mid cap", "small": "Small cap", "micro": "Micro cap", "": "Unclassified"}
var assetLabel = map[string]string{"equity": "Equity", "debt": "Debt", "cash": "Cash & equivalents", "other": "Other",
	"gold": "Gold", "silver": "Silver", "hybrid": "Hybrid", "real_estate": "Real estate"}

// LookThrough combines direct holdings with what the funds own (weight × fund value).
// Direct ETFs count as one security (no index look-through). Funds without portfolio data are
// counted in their asset class with sector "Funds (no portfolio data)".
func LookThrough(positions []Position) Exposure {
	var ex Exposure
	rows := map[string]*ExposureRow{}
	sectors := map[string]float64{}
	mcaps := map[string]float64{}
	assets := map[string]float64{}
	srcs := map[string]map[string]float64{}

	addStock := func(key, name, symbol string, instr int64, sector, mcap string, direct bool, v float64, from string) {
		r := rows[key]
		if r == nil {
			r = &ExposureRow{Key: key, Name: name, Symbol: symbol, InstrumentID: instr, Sector: sector, Mcap: mcap}
			rows[key] = r
			srcs[key] = map[string]float64{}
		}
		if r.Symbol == "" {
			r.Symbol = symbol
		}
		if r.Sector == "" || r.Sector == unknownSector {
			r.Sector = sector
		}
		if r.Mcap == "" {
			r.Mcap = mcap
		}
		if direct {
			r.Direct += v
		} else {
			r.ViaFunds += v
		}
		srcs[key][from] += v
	}

	for _, p := range positions {
		if p.Value <= 0 {
			continue
		}
		ex.Total += p.Value
		if !p.IsFund {
			cls := p.AssetClass
			if cls == "" {
				cls = "equity"
			}
			assets[cls] += p.Value
			if cls != "equity" {
				continue
			}
			ex.EquityTotal += p.Value
			sec := orDefault(p.Sector, unknownSector)
			if p.AssetType == "etf" {
				sec = "ETFs"
			}
			sectors[sec] += p.Value
			mcaps[p.Mcap] += p.Value
			key := FundHolding{InstrumentID: p.InstrumentID, ISIN: p.ISIN, Name: p.Name}.Key()
			addStock(key, p.Name, p.Symbol, p.InstrumentID, sec, p.Mcap, true, p.Value, "Direct")
			continue
		}
		ex.FundValue += p.Value
		if len(p.Holdings) == 0 {
			ex.MissingFunds = append(ex.MissingFunds, p.Name)
			cls := orDefault(p.AssetClass, "other")
			assets[cls] += p.Value
			if cls == "equity" || cls == "hybrid" {
				ex.EquityTotal += p.Value
				sectors[fundsNoData] += p.Value
				mcaps[""] += p.Value
			}
			continue
		}
		ex.LookedThrough += p.Value
		// Normalise weights so the fund's value is fully allocated (files rarely sum to exactly 100).
		sum := 0.0
		for _, h := range p.Holdings {
			sum += h.WeightPct
		}
		if sum <= 0 {
			continue
		}
		for _, h := range p.Holdings {
			v := p.Value * h.WeightPct / sum
			at := metalBucket(orDefault(h.AssetType, "equity"), h.Name, p.AssetClass)
			assets[at] += v
			if at != "equity" {
				continue
			}
			ex.EquityTotal += v
			sec := orDefault(h.Sector, unknownSector)
			sectors[sec] += v
			mcaps[h.Mcap] += v
			addStock(h.Key(), h.Name, h.Symbol, h.InstrumentID, sec, h.Mcap, false, v, p.Name)
		}
	}

	for k, r := range rows {
		r.Total = r.Direct + r.ViaFunds
		r.Pct = round(pct(r.Total, ex.Total), 2)
		r.Direct, r.ViaFunds, r.Total = round(r.Direct, 2), round(r.ViaFunds, 2), round(r.Total, 2)
		r.Sector = orDefault(r.Sector, unknownSector)
		for name, v := range srcs[k] {
			r.Sources = append(r.Sources, ExposureSource{Name: name, Value: round(v, 2)})
		}
		sort.Slice(r.Sources, func(i, j int) bool { return r.Sources[i].Value > r.Sources[j].Value })
		ex.Stocks = append(ex.Stocks, *r)
	}
	sort.Slice(ex.Stocks, func(i, j int) bool {
		if ex.Stocks[i].Total != ex.Stocks[j].Total {
			return ex.Stocks[i].Total > ex.Stocks[j].Total
		}
		return ex.Stocks[i].Key < ex.Stocks[j].Key
	})
	ex.Sectors = buckets(sectors, nil, ex.Total)
	ex.Mcap = buckets(mcaps, mcapLabel, ex.Total)
	ex.AssetTypes = buckets(assets, assetLabel, ex.Total)
	if ex.FundValue > 0 {
		ex.CoveragePct = round(pct(ex.LookedThrough, ex.FundValue), 2)
	}
	ex.Total, ex.EquityTotal, ex.FundValue, ex.LookedThrough = round(ex.Total, 2), round(ex.EquityTotal, 2), round(ex.FundValue, 2), round(ex.LookedThrough, 2)
	if ex.Stocks == nil {
		ex.Stocks = []ExposureRow{}
	}
	if ex.MissingFunds == nil {
		ex.MissingFunds = []string{}
	}
	return ex
}

var (
	goldRe   = regexp.MustCompile(`(?i)\bgold\b`)
	silverRe = regexp.MustCompile(`(?i)\bsilver\b`)
)

// metalBucket moves a fund's "other" line to gold / silver: bullion ("GOLD .995 1KG BAR"), gold/silver
// ETF units held by a FoF ("SBI Gold ETF"), or any "other" line of a fund that is itself a gold/silver
// fund. mf_holding only knows equity | debt | cash | other.
func metalBucket(assetType, name, fundClass string) string {
	if assetType != "other" {
		return assetType
	}
	switch {
	case goldRe.MatchString(name):
		return "gold"
	case silverRe.MatchString(name):
		return "silver"
	case fundClass == "gold" || fundClass == "silver":
		return fundClass
	}
	return assetType
}

func buckets(m map[string]float64, labels map[string]string, total float64) []Bucket {
	out := make([]Bucket, 0, len(m))
	for k, v := range m {
		if v <= 0 {
			continue
		}
		label := k
		if l, ok := labels[k]; ok {
			label = l
		}
		out = append(out, Bucket{Key: k, Label: label, Value: round(v, 2), Pct: round(pct(v, total), 2)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

// ---------- overlap ----------

type CommonStock struct {
	Key     string  `json:"key"`
	Name    string  `json:"name"`
	WeightA float64 `json:"weightA"`
	WeightB float64 `json:"weightB"`
	Min     float64 `json:"min"`
}

// Overlap is the common-weight overlap of two funds' equity portfolios: Σ over shared stocks of
// min(weight in A, weight in B), in % (0 = nothing in common, 100 = identical). Weights are the
// funds' reported % of net assets; equal-key lines inside one fund are summed first.
func Overlap(a, b []FundHolding) (float64, []CommonStock) {
	wa, na := equityWeights(a)
	wb, _ := equityWeights(b)
	var common []CommonStock
	total := 0.0
	for k, x := range wa {
		y, ok := wb[k]
		if !ok {
			continue
		}
		m := math.Min(x, y)
		total += m
		common = append(common, CommonStock{Key: k, Name: na[k], WeightA: round(x, 4), WeightB: round(y, 4), Min: round(m, 4)})
	}
	sort.Slice(common, func(i, j int) bool {
		if common[i].Min != common[j].Min {
			return common[i].Min > common[j].Min
		}
		return common[i].Key < common[j].Key
	})
	return round(total, 2), common
}

func equityWeights(hs []FundHolding) (map[string]float64, map[string]string) {
	w := map[string]float64{}
	n := map[string]string{}
	for _, h := range hs {
		if orDefault(h.AssetType, "equity") != "equity" || h.WeightPct <= 0 {
			continue
		}
		k := h.Key()
		w[k] += h.WeightPct
		if n[k] == "" {
			n[k] = h.Name
		}
	}
	return w, n
}

type OverlapFund struct {
	SchemeCode int32   `json:"schemeCode"`
	Name       string  `json:"name"`
	Value      float64 `json:"value"`
	HasData    bool    `json:"hasData"`
	AsOf       string  `json:"asOf,omitempty"`
}

type OverlapPair struct {
	A, B        int           `json:"-"`
	SchemeA     int32         `json:"schemeA"`
	SchemeB     int32         `json:"schemeB"`
	OverlapPct  float64       `json:"overlapPct"`
	CommonCount int           `json:"commonCount"`
	Top         []CommonStock `json:"top"` // top 10 shared stocks
}

type OverlapMatrix struct {
	Funds  []OverlapFund `json:"funds"`
	Matrix [][]*float64  `json:"matrix"` // nil where a fund has no data; diagonal = 100
	Pairs  []OverlapPair `json:"pairs"`  // sorted by overlap desc
}

// OverlapAll computes the pairwise matrix for the user's funds (one entry per scheme).
func OverlapAll(funds []Position) OverlapMatrix {
	m := OverlapMatrix{Funds: []OverlapFund{}, Matrix: [][]*float64{}, Pairs: []OverlapPair{}}
	for _, f := range funds {
		m.Funds = append(m.Funds, OverlapFund{SchemeCode: f.SchemeCode, Name: f.Name, Value: round(f.Value, 2), HasData: len(f.Holdings) > 0, AsOf: f.PortfolioAsOf})
	}
	n := len(funds)
	m.Matrix = make([][]*float64, n)
	for i := range m.Matrix {
		m.Matrix[i] = make([]*float64, n)
	}
	for i := 0; i < n; i++ {
		if len(funds[i].Holdings) == 0 {
			continue
		}
		hundred := 100.0
		m.Matrix[i][i] = &hundred
		for j := i + 1; j < n; j++ {
			if len(funds[j].Holdings) == 0 {
				continue
			}
			o, common := Overlap(funds[i].Holdings, funds[j].Holdings)
			v := o
			m.Matrix[i][j], m.Matrix[j][i] = &v, &v
			top := common
			if len(top) > 10 {
				top = top[:10]
			}
			if top == nil {
				top = []CommonStock{}
			}
			m.Pairs = append(m.Pairs, OverlapPair{A: i, B: j, SchemeA: funds[i].SchemeCode, SchemeB: funds[j].SchemeCode, OverlapPct: o, CommonCount: len(common), Top: top})
		}
	}
	sort.SliceStable(m.Pairs, func(i, j int) bool { return m.Pairs[i].OverlapPct > m.Pairs[j].OverlapPct })
	return m
}
