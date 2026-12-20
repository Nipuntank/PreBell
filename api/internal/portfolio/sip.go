package portfolio

import (
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

// NavPoint is one historical NAV.
type NavPoint struct {
	Date time.Time
	NAV  decimal.Decimal
}

// SIPInstalment is one generated SIP purchase.
type SIPInstalment struct {
	Scheduled time.Time       `json:"scheduled"` // the SIP date
	NavDate   time.Time       `json:"navDate"`   // allotment date (next NAV date on/after scheduled)
	NAV       decimal.Decimal `json:"nav"`
	Amount    decimal.Decimal `json:"amount"`    // net of stamp duty (= units × NAV before rounding)
	StampDuty decimal.Decimal `json:"stampDuty"` // 0.005% on purchases from 1 Jul 2020
	Units     decimal.Decimal `json:"units"`     // 3 decimals, as RTAs allot
}

// ErrNavMissing: NAV history does not cover one or more SIP dates.
type ErrNavMissing struct{ Dates []time.Time }

func (e *ErrNavMissing) Error() string { return "NAV history missing for some SIP dates" }

var ErrSIPInput = errors.New("invalid SIP input")

var stampDutyFrom = time.Date(2020, 7, 1, 0, 0, 0, 0, time.UTC)

// SIPDates returns the monthly SIP dates from start to end (inclusive). day is 1..31 and is clamped
// to the month length (e.g. day 31 → 30 Apr, 28/29 Feb). The first date is the first one >= start.
func SIPDates(start, end time.Time, day int) []time.Time {
	start, end = dateOnly(start), dateOnly(end)
	var out []time.Time
	y, m := start.Year(), start.Month()
	for i := 0; i < 1200; i++ {
		d := clampDay(y, m, day)
		if d.After(end) {
			break
		}
		if !d.Before(start) {
			out = append(out, d)
		}
		m++
		if m > 12 {
			m, y = 1, y+1
		}
	}
	return out
}

func clampDay(y int, m time.Month, day int) time.Time {
	last := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > last {
		day = last
	}
	return time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
}

// GenerateSIP builds the instalments using the first NAV on/after each SIP date (within maxGapDays,
// covering weekends/holidays). historyEnd is the latest NAV date published for the scheme: SIP dates
// after it are skipped (not allotted yet); earlier dates with no NAV in navs are reported as missing.
func GenerateSIP(amount decimal.Decimal, day int, start, end, historyEnd time.Time, navs []NavPoint) ([]SIPInstalment, error) {
	if !amount.IsPositive() || day < 1 || day > 31 || end.Before(start) {
		return nil, ErrSIPInput
	}
	ns := append([]NavPoint(nil), navs...)
	sort.Slice(ns, func(i, j int) bool { return ns[i].Date.Before(ns[j].Date) })
	const maxGapDays = 10
	historyEnd = dateOnly(historyEnd)
	var out []SIPInstalment
	var missing []time.Time
	for _, d := range SIPDates(start, end, day) {
		if d.After(historyEnd) {
			continue // NAV for this date not published yet
		}
		i := sort.Search(len(ns), func(i int) bool { return !dateOnly(ns[i].Date).Before(d) })
		if i == len(ns) || dateOnly(ns[i].Date).Sub(d).Hours()/24 > maxGapDays || !ns[i].NAV.IsPositive() {
			missing = append(missing, d)
			continue
		}
		p := ns[i]
		stamp := decimal.Zero
		if !d.Before(stampDutyFrom) {
			stamp = amount.Mul(decimal.RequireFromString("0.00005")).Round(2)
		}
		net := amount.Sub(stamp)
		units := net.Div(p.NAV).Round(3)
		out = append(out, SIPInstalment{Scheduled: d, NavDate: dateOnly(p.Date), NAV: p.NAV, Amount: net, StampDuty: stamp, Units: units})
	}
	if len(missing) > 0 {
		return out, &ErrNavMissing{Dates: missing}
	}
	return out, nil
}

// ---------- benchmark ----------

type IndexPoint struct {
	Date  time.Time
	Close decimal.Decimal
}

type BenchmarkResult struct {
	Value decimal.Decimal `json:"value"` // what the same cash flows would be worth in the index today
	XIRR  *float64        `json:"xirr"`
}

// Benchmark replays the portfolio's cash flows (buys negative, sells/dividends positive) into the index:
// each buy purchases index units at that day's close (or the previous available close), each inflow sells
// units. Returns nil when the index history doesn't cover the first flow.
func Benchmark(flows []Flow, series []IndexPoint, today time.Time) *BenchmarkResult {
	if len(flows) == 0 || len(series) == 0 {
		return nil
	}
	s := append([]IndexPoint(nil), series...)
	sort.Slice(s, func(i, j int) bool { return s[i].Date.Before(s[j].Date) })
	fs := append([]Flow(nil), flows...)
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Date.Before(fs[j].Date) })
	closeOn := func(d time.Time) (decimal.Decimal, bool) {
		i := sort.Search(len(s), func(i int) bool { return dateOnly(s[i].Date).After(dateOnly(d)) })
		if i == 0 {
			// before history: allow a close within 7 days after
			if dateOnly(s[0].Date).Sub(dateOnly(d)).Hours()/24 <= 7 {
				return s[0].Close, true
			}
			return decimal.Zero, false
		}
		return s[i-1].Close, true
	}
	units := decimal.Zero
	out := make([]Flow, 0, len(fs)+1)
	for _, f := range fs {
		c, ok := closeOn(f.Date)
		if !ok || !c.IsPositive() {
			return nil
		}
		units = units.Sub(decimal.NewFromFloat(f.Amount).Div(c))
		out = append(out, f)
	}
	last := s[len(s)-1].Close
	val := units.Mul(last).Round(2)
	res := &BenchmarkResult{Value: val}
	out = append(out, Flow{Date: today, Amount: val.InexactFloat64()})
	if x, err := XIRR(out); err == nil {
		res.XIRR = &x
	}
	return res
}

// MarshalJSON renders dates as YYYY-MM-DD.
func (s SIPInstalment) MarshalJSON() ([]byte, error) {
	type alias struct {
		Scheduled string          `json:"scheduled"`
		NavDate   string          `json:"navDate"`
		NAV       decimal.Decimal `json:"nav"`
		Amount    decimal.Decimal `json:"amount"`
		StampDuty decimal.Decimal `json:"stampDuty"`
		Units     decimal.Decimal `json:"units"`
	}
	return json.Marshal(alias{s.Scheduled.Format("2006-01-02"), s.NavDate.Format("2006-01-02"), s.NAV, s.Amount, s.StampDuty, s.Units})
}
