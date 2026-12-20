package analysis

import (
	"encoding/json"
	"math"
	"sort"
	"time"
)

// TradingDaysPerYear annualises daily statistics.
const TradingDaysPerYear = 252

// ValuePoint is the portfolio value at the end of a day plus the net money put in that day
// (buys − sells/redemptions), so returns are not distorted by deposits and withdrawals.
type ValuePoint struct {
	Date  time.Time `json:"date"`
	Value float64   `json:"value"`
	Flow  float64   `json:"flow"`
}

type DailyReturn struct {
	Date time.Time
	R    float64
}

// FlowAdjustedReturns: r_t = (V_t − F_t) / V_{t−1} − 1. Days whose previous value is ≤ 0 are skipped.
func FlowAdjustedReturns(pts []ValuePoint) []DailyReturn {
	ps := append([]ValuePoint(nil), pts...)
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Date.Before(ps[j].Date) })
	var out []DailyReturn
	for i := 1; i < len(ps); i++ {
		prev := ps[i-1].Value
		if prev <= 0 {
			continue
		}
		out = append(out, DailyReturn{Date: day(ps[i].Date), R: (ps[i].Value-ps[i].Flow)/prev - 1})
	}
	return out
}

// PriceReturns are simple close-to-close returns of an index / price series.
func PriceReturns(pts []ValuePoint) []DailyReturn {
	cp := make([]ValuePoint, len(pts))
	for i, p := range pts {
		cp[i] = ValuePoint{Date: p.Date, Value: p.Value}
	}
	return FlowAdjustedReturns(cp)
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

// StdDev is the sample standard deviation (n − 1).
func StdDev(xs []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	m := mean(xs)
	s := 0.0
	for _, x := range xs {
		s += (x - m) * (x - m)
	}
	return math.Sqrt(s / float64(len(xs)-1))
}

// Volatility is the annualised standard deviation of daily returns (fraction, 0.15 = 15%).
func Volatility(rs []float64) float64 { return StdDev(rs) * math.Sqrt(TradingDaysPerYear) }

// Beta = cov(p, b) / var(b) over days present in both series (sample statistics).
// Returns (beta, days used); beta is NaN when fewer than 20 common days or the benchmark is flat.
func Beta(port, bench []DailyReturn) (float64, int) {
	bm := map[time.Time]float64{}
	for _, b := range bench {
		bm[day(b.Date)] = b.R
	}
	var xs, ys []float64
	for _, p := range port {
		if b, ok := bm[day(p.Date)]; ok {
			xs = append(xs, b)
			ys = append(ys, p.R)
		}
	}
	n := len(xs)
	if n < 20 {
		return math.NaN(), n
	}
	mx, my := mean(xs), mean(ys)
	cov, vx := 0.0, 0.0
	for i := range xs {
		cov += (xs[i] - mx) * (ys[i] - my)
		vx += (xs[i] - mx) * (xs[i] - mx)
	}
	if vx == 0 {
		return math.NaN(), n
	}
	return cov / vx, n
}

type Drawdown struct {
	MaxPct     float64   `json:"maxPct"` // negative %, e.g. -18.4
	PeakDate   time.Time `json:"peakDate"`
	TroughDate time.Time `json:"troughDate"`
	Recovered  bool      `json:"recovered"`
}

// MaxDrawdown on the growth index built from returns (flows removed): worst peak-to-trough fall.
// The starting level (before the first return) counts as a peak dated the day before the first return.
func MaxDrawdown(rs []DailyReturn) Drawdown {
	var dd Drawdown
	if len(rs) == 0 {
		return dd
	}
	idx, peak := 1.0, 1.0
	peakDate := rs[0].Date.AddDate(0, 0, -1)
	worst, worstPeak := 0.0, 1.0
	for _, r := range rs {
		idx *= 1 + r.R
		if idx > peak {
			peak, peakDate = idx, r.Date
		}
		if d := idx/peak - 1; d < worst {
			worst, worstPeak = d, peak
			dd.PeakDate, dd.TroughDate = peakDate, r.Date
		}
	}
	if worst < 0 {
		idx = 1.0
		for _, r := range rs {
			idx *= 1 + r.R
			if r.Date.After(dd.TroughDate) && idx >= worstPeak {
				dd.Recovered = true
				break
			}
		}
	}
	dd.MaxPct = round(worst*100, 2)
	return dd
}

// Sharpe = (annualised mean return − risk-free) / annualised volatility. rfPct is annual %.
// Arithmetic annualisation: mean(daily) × 252.
func Sharpe(rs []float64, rfPct float64) float64 {
	v := Volatility(rs)
	if v == 0 {
		return math.NaN()
	}
	return (mean(rs)*TradingDaysPerYear - rfPct/100) / v
}

// CAGR of the flow-free growth index over the calendar span of the returns.
func CAGR(rs []DailyReturn) float64 {
	if len(rs) < 2 {
		return math.NaN()
	}
	idx := 1.0
	for _, r := range rs {
		idx *= 1 + r.R
	}
	years := rs[len(rs)-1].Date.Sub(rs[0].Date.AddDate(0, 0, -1)).Hours() / 24 / 365
	if years <= 0 || idx <= 0 {
		return math.NaN()
	}
	return math.Pow(idx, 1/years) - 1
}

type RiskMetrics struct {
	From           string   `json:"from"`
	To             string   `json:"to"`
	Days           int      `json:"days"`
	VolatilityPct  *float64 `json:"volatilityPct"`
	Beta           *float64 `json:"beta"`
	BetaDays       int      `json:"betaDays"`
	MaxDrawdown    Drawdown `json:"maxDrawdown"`
	Sharpe         *float64 `json:"sharpe"`
	RiskFreePct    float64  `json:"riskFreePct"`
	ReturnPct      *float64 `json:"returnPct"` // flow-free return over the window
	CAGRPct        *float64 `json:"cagrPct"`   // annualised
	BenchVolPct    *float64 `json:"benchVolatilityPct"`
	BenchReturnPct *float64 `json:"benchReturnPct"`
	BenchMaxDDPct  *float64 `json:"benchMaxDrawdownPct"`
	Note           string   `json:"note,omitempty"`
}

func fp(x float64, n int) *float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return nil
	}
	v := round(x, n)
	return &v
}

// Risk computes every metric for one window. bench is the NIFTY 50 close series.
func Risk(pts []ValuePoint, bench []ValuePoint, rfPct float64) RiskMetrics {
	rs := FlowAdjustedReturns(pts)
	m := RiskMetrics{RiskFreePct: rfPct, Days: len(rs)}
	if len(rs) == 0 {
		m.Note = "Not enough history yet (needs daily portfolio values)."
		return m
	}
	m.From, m.To = rs[0].Date.Format("2006-01-02"), rs[len(rs)-1].Date.Format("2006-01-02")
	xs := make([]float64, len(rs))
	growth := 1.0
	for i, r := range rs {
		xs[i] = r.R
		growth *= 1 + r.R
	}
	if len(rs) >= 2 {
		m.VolatilityPct = fp(Volatility(xs)*100, 2)
		m.Sharpe = fp(Sharpe(xs, rfPct), 2)
	}
	m.ReturnPct = fp((growth-1)*100, 2)
	if len(rs) >= 60 {
		m.CAGRPct = fp(CAGR(rs)*100, 2)
	}
	m.MaxDrawdown = MaxDrawdown(rs)
	// Only the benchmark days inside the portfolio window.
	var bw []ValuePoint
	first := rs[0].Date.AddDate(0, 0, -7)
	for _, b := range bench {
		if !b.Date.Before(first) && !b.Date.After(rs[len(rs)-1].Date) {
			bw = append(bw, b)
		}
	}
	br := PriceReturns(bw)
	var brIn []DailyReturn
	for _, r := range br {
		if !r.Date.Before(rs[0].Date) {
			brIn = append(brIn, r)
		}
	}
	b, n := Beta(rs, brIn)
	m.Beta, m.BetaDays = fp(b, 2), n
	if len(brIn) >= 2 {
		bx := make([]float64, len(brIn))
		g := 1.0
		for i, r := range brIn {
			bx[i] = r.R
			g *= 1 + r.R
		}
		m.BenchVolPct = fp(Volatility(bx)*100, 2)
		m.BenchReturnPct = fp((g-1)*100, 2)
		dd := MaxDrawdown(brIn)
		m.BenchMaxDDPct = fp(dd.MaxPct, 2)
	}
	if len(rs) < 60 {
		m.Note = "Under 60 trading days of history — treat these numbers as rough."
	}
	return m
}

// MarshalJSON renders the dates as YYYY-MM-DD (empty when there was no drawdown).
func (d Drawdown) MarshalJSON() ([]byte, error) {
	ds := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format("2006-01-02")
	}
	return json.Marshal(struct {
		MaxPct     float64 `json:"maxPct"`
		PeakDate   string  `json:"peakDate"`
		TroughDate string  `json:"troughDate"`
		Recovered  bool    `json:"recovered"`
	}{d.MaxPct, ds(d.PeakDate), ds(d.TroughDate), d.Recovered})
}
