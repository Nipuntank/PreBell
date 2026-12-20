package analysis

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ---------- concentration warnings ----------

type Warning struct {
	Kind     string  `json:"kind"`     // stock | sector | overlap | missing_data
	Severity string  `json:"severity"` // high | medium | info
	Title    string  `json:"title"`
	Detail   string  `json:"detail"`
	Pct      float64 `json:"pct"`
	Limit    float64 `json:"limit"`
}

// Concentration flags single stocks / sectors above the limits (look-through %), heavily
// overlapping fund pairs, and funds whose portfolio is unknown. Over 1.5× the limit = high.
func Concentration(ex Exposure, ov *OverlapMatrix, p Prefs) []Warning {
	out := []Warning{}
	sev := func(v, lim float64) string {
		if v >= lim*1.5 {
			return "high"
		}
		return "medium"
	}
	for _, s := range ex.Stocks {
		if s.Pct > p.StockMaxPct {
			name := s.Name
			if s.Symbol != "" {
				name = s.Symbol
			}
			d := fmt.Sprintf("%s is %.1f%% of your portfolio (limit %.0f%%)", name, s.Pct, p.StockMaxPct)
			if s.ViaFunds > 0 && s.Direct > 0 {
				d += fmt.Sprintf(" — ₹%s direct + ₹%s through funds", INR(s.Direct), INR(s.ViaFunds))
			} else if s.ViaFunds > 0 {
				d += " — all through funds"
			}
			out = append(out, Warning{Kind: "stock", Severity: sev(s.Pct, p.StockMaxPct), Title: "Single-stock concentration: " + name, Detail: d, Pct: s.Pct, Limit: p.StockMaxPct})
		}
	}
	for _, b := range ex.Sectors {
		if b.Key == unknownSector || b.Key == fundsNoData || b.Key == "ETFs" {
			continue
		}
		if b.Pct > p.SectorMaxPct {
			out = append(out, Warning{Kind: "sector", Severity: sev(b.Pct, p.SectorMaxPct), Title: "Sector concentration: " + b.Label,
				Detail: fmt.Sprintf("%s is %.1f%% of your portfolio (limit %.0f%%)", b.Label, b.Pct, p.SectorMaxPct), Pct: b.Pct, Limit: p.SectorMaxPct})
		}
	}
	if ov != nil {
		for _, pr := range ov.Pairs {
			if pr.OverlapPct > p.FundOverlapPct {
				a, b := ov.Funds[pr.A].Name, ov.Funds[pr.B].Name
				out = append(out, Warning{Kind: "overlap", Severity: sev(pr.OverlapPct, p.FundOverlapPct), Title: "High fund overlap",
					Detail: fmt.Sprintf("%s and %s share %.1f%% of their portfolios (%d common stocks)", a, b, pr.OverlapPct, pr.CommonCount),
					Pct:    pr.OverlapPct, Limit: p.FundOverlapPct})
			}
		}
	}
	if len(ex.MissingFunds) > 0 {
		out = append(out, Warning{Kind: "missing_data", Severity: "info", Title: "Some funds could not be looked through",
			Detail: "No monthly portfolio yet for: " + strings.Join(ex.MissingFunds, ", ") + ". Their value is shown as \"" + fundsNoData + "\"."})
	}
	rank := map[string]int{"high": 0, "medium": 1, "info": 2}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Severity] < rank[out[j].Severity] })
	return out
}

// ---------- Regular vs Direct ----------

type Scheme struct {
	Code   int32    `json:"schemeCode"`
	Name   string   `json:"name"`
	AMC    string   `json:"amc"`
	Plan   string   `json:"plan"`   // direct | regular
	Option string   `json:"option"` // growth | idcw | idcw_reinvest | bonus
	TER    *float64 `json:"ter"`    // %
	Active bool     `json:"active"`
}

var (
	reParen    = regexp.MustCompile(`\([^)]*\)`)
	rePlanWord = regexp.MustCompile(`(?i)\b(direct|regular|plan|option|growth|cumulative|idcw|dividend|payout|reinvestment|reinvest|re-investment|income distribution cum capital withdrawal|bonus|monthly|quarterly|half yearly|annual|daily|weekly|fortnightly|of|the|fund|scheme)\b`)
	reNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)
)

// NormalizeFundName strips plan / option words so the Direct and Regular plans of one fund match:
// "Axis Large Cap Fund - Regular Plan - Growth" → "axis large cap".
func NormalizeFundName(name string) string {
	s := strings.ToLower(reParen.ReplaceAllString(name, " "))
	s = strings.ReplaceAll(s, "&", " and ")
	s = rePlanWord.ReplaceAllString(s, " ")
	s = reNonAlnum.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(s), " ")
}

func optionFamily(o string) string {
	switch o {
	case "idcw", "idcw_reinvest":
		return "idcw"
	case "":
		return "growth"
	}
	return o
}

// FindDirectTwin returns the Direct plan of the same fund (same AMC, same normalised name, same
// option family; an exact option match is preferred, then an active scheme with a TER).
func FindDirectTwin(reg Scheme, candidates []Scheme) *Scheme {
	key := NormalizeFundName(reg.Name)
	var best *Scheme
	score := -1
	for i := range candidates {
		c := candidates[i]
		if c.Code == reg.Code || c.Plan != "direct" || !strings.EqualFold(strings.TrimSpace(c.AMC), strings.TrimSpace(reg.AMC)) {
			continue
		}
		if NormalizeFundName(c.Name) != key || optionFamily(c.Option) != optionFamily(reg.Option) {
			continue
		}
		s := 0
		if c.Option == reg.Option {
			s += 4
		}
		if c.Active {
			s += 2
		}
		if c.TER != nil {
			s++
		}
		if s > score || (s == score && best != nil && c.Code < best.Code) {
			best, score = &candidates[i], s
		}
	}
	return best
}

type CostRow struct {
	SchemeCode   int32    `json:"schemeCode"`
	Name         string   `json:"name"`
	Value        float64  `json:"value"`
	RegularTER   *float64 `json:"regularTer"`
	Direct       *Scheme  `json:"direct"`
	TERGap       *float64 `json:"terGap"`       // percentage points
	YearlyExtra  *float64 `json:"yearlyExtra"`  // ₹ per year at today's value
	TenYearExtra *float64 `json:"tenYearExtra"` // ₹ over 10 years, value growing at growthPct
	Note         string   `json:"note,omitempty"`
}

// YearlyCost is the extra ₹ a year from the TER gap on value (both TERs in %).
func YearlyCost(value, terRegular, terDirect float64) float64 {
	return value * (terRegular - terDirect) / 100
}

// TenYearCost compounds: the regular plan grows at g − terReg, the direct at g − terDir; the
// difference in ending value after n years is what the commission costs.
func TenYearCost(value, terRegular, terDirect, growthPct float64, years int) float64 {
	gr, gd := 1+(growthPct-terRegular)/100, 1+(growthPct-terDirect)/100
	r, d := value, value
	for i := 0; i < years; i++ {
		r *= gr
		d *= gd
	}
	return d - r
}

// CostCheck builds one row per Regular-plan holding.
func CostCheck(reg Scheme, value float64, twin *Scheme, growthPct float64) CostRow {
	row := CostRow{SchemeCode: reg.Code, Name: reg.Name, Value: round(value, 2), RegularTER: reg.TER, Direct: twin}
	switch {
	case twin == nil:
		row.Note = "No Direct plan of this fund found in the AMFI list."
	case reg.TER == nil || twin.TER == nil:
		row.Note = "TER not loaded for one of the plans yet (job mf_ter)."
	default:
		gap := round(*reg.TER-*twin.TER, 3)
		y := round(YearlyCost(value, *reg.TER, *twin.TER), 0)
		t := round(TenYearCost(value, *reg.TER, *twin.TER, growthPct, 10), 0)
		row.TERGap, row.YearlyExtra, row.TenYearExtra = &gap, &y, &t
	}
	return row
}

// ---------- SIP tracker ----------

// SIPTxn is one SIP instalment that was actually allotted.
type SIPTxn struct {
	Date      time.Time  // allotment (NAV) date
	Scheduled *time.Time // SIP date when known (sip_generator external_id), else nil
	Amount    float64
}

type SIPStatus struct {
	Day           int      `json:"day"`
	Amount        float64  `json:"amount"`
	First         string   `json:"first"`
	Last          string   `json:"last"`
	Expected      int      `json:"expected"`
	Actual        int      `json:"actual"`
	Missed        []string `json:"missed"` // scheduled dates with no instalment
	NextDue       string   `json:"nextDue,omitempty"`
	Status        string   `json:"status"` // active | missed_recent | stopped
	TotalInvested float64  `json:"totalInvested"`
}

// SIPGraceDays: an instalment allotted up to this many days after (or 3 before) the SIP date counts.
const SIPGraceDays = 7

// TrackSIP infers the SIP day (most common scheduled day) and amount (most recent instalment), lists
// expected monthly dates from the first instalment to today, and reports dates without an instalment.
// Two or more trailing misses → "stopped" (those months are not counted as missed); one → "missed_recent".
func TrackSIP(txns []SIPTxn, today time.Time) *SIPStatus {
	if len(txns) == 0 {
		return nil
	}
	ts := append([]SIPTxn(nil), txns...)
	sort.Slice(ts, func(i, j int) bool { return ts[i].Date.Before(ts[j].Date) })
	today = day(today)
	counts := map[int]int{}
	for _, t := range ts {
		d := t.Date
		if t.Scheduled != nil {
			d = *t.Scheduled
		}
		counts[d.Day()]++
	}
	sipDay, best := 1, -1
	for d, c := range counts {
		if c > best || (c == best && d < sipDay) {
			sipDay, best = d, c
		}
	}
	st := &SIPStatus{Day: sipDay, Amount: ts[len(ts)-1].Amount, First: ts[0].Date.Format("2006-01-02"), Last: ts[len(ts)-1].Date.Format("2006-01-02"), Missed: []string{}}
	for _, t := range ts {
		st.TotalInvested += t.Amount
	}
	st.TotalInvested = round(st.TotalInvested, 2)
	first := day(ts[0].Date)
	if ts[0].Scheduled != nil {
		first = day(*ts[0].Scheduled)
	}
	used := make([]bool, len(ts))
	var expected []time.Time
	var hit []bool
	y, m := first.Year(), first.Month()
	for i := 0; i < 1200; i++ {
		d := clampDay(y, m, sipDay)
		m++
		if m > 12 {
			m, y = 1, y+1
		}
		if d.Before(first.AddDate(0, 0, -3)) {
			continue
		}
		if d.After(today) {
			st.NextDue = d.Format("2006-01-02")
			break
		}
		found := matchSIP(ts, used, d)
		if !found && d.AddDate(0, 0, SIPGraceDays).After(today) {
			st.NextDue = d.Format("2006-01-02") // due now, allotment may still come
			break
		}
		expected = append(expected, d)
		hit = append(hit, found)
	}
	// trailing misses
	trail := 0
	for i := len(hit) - 1; i >= 0 && !hit[i]; i-- {
		trail++
	}
	st.Status = "active"
	end := len(expected)
	switch {
	case trail >= 2:
		st.Status = "stopped"
		end = len(expected) - trail
		st.NextDue = ""
	case trail == 1:
		st.Status = "missed_recent"
	}
	for i := 0; i < end; i++ {
		st.Expected++
		if hit[i] {
			st.Actual++
		} else {
			st.Missed = append(st.Missed, expected[i].Format("2006-01-02"))
		}
	}
	return st
}

func matchSIP(ts []SIPTxn, used []bool, d time.Time) bool {
	for i, t := range ts {
		if used[i] {
			continue
		}
		ref := day(t.Date)
		if t.Scheduled != nil {
			if day(*t.Scheduled).Equal(d) {
				used[i] = true
				return true
			}
			continue
		}
		if !ref.Before(d.AddDate(0, 0, -3)) && !ref.After(d.AddDate(0, 0, SIPGraceDays)) {
			used[i] = true
			return true
		}
	}
	return false
}

func clampDay(y int, m time.Month, d int) time.Time {
	for m > 12 {
		m -= 12
		y++
	}
	last := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if d > last {
		d = last
	}
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ---------- dividends ----------

type DividendAction struct {
	InstrumentID int64
	Symbol       string
	Name         string
	ExDate       time.Time
	PerShare     float64
}

type DividendRow struct {
	InstrumentID int64   `json:"instrumentId"`
	Symbol       string  `json:"symbol"`
	Name         string  `json:"name"`
	ExDate       string  `json:"exDate"`
	PerShare     float64 `json:"perShare"`
	Qty          float64 `json:"qty"`
	Amount       float64 `json:"amount"`
	Upcoming     bool    `json:"upcoming"`
	Estimated    bool    `json:"estimated"` // qty assumed (holding has no dated transactions)
}

// QtyAt returns the shares held at the end of the day before exDate, and whether that is an estimate.
type QtyAt func(instrumentID int64, exDate time.Time) (qty float64, estimated bool)

// DividendIncome multiplies each dividend by the shares held before its ex-date.
func DividendIncome(acts []DividendAction, qtyAt QtyAt, today time.Time) (rows []DividendRow, received, upcoming float64) {
	rows = []DividendRow{}
	today = day(today)
	for _, a := range acts {
		if a.PerShare <= 0 {
			continue
		}
		q, est := qtyAt(a.InstrumentID, a.ExDate)
		if q <= 0 {
			continue
		}
		amt := round(q*a.PerShare, 2)
		up := day(a.ExDate).After(today)
		rows = append(rows, DividendRow{InstrumentID: a.InstrumentID, Symbol: a.Symbol, Name: a.Name, ExDate: a.ExDate.Format("2006-01-02"),
			PerShare: a.PerShare, Qty: q, Amount: amt, Upcoming: up, Estimated: est})
		if up {
			upcoming += amt
		} else {
			received += amt
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ExDate > rows[j].ExDate })
	return rows, round(received, 2), round(upcoming, 2)
}
