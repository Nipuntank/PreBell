package analysis

import (
	"sort"
	"time"
)

// Daily portfolio value series, rebuilt from holdings + price history (snapshot backfill and the
// risk window). Pure: the caller loads prices, transactions and corporate actions.

type QtyChange struct {
	Date time.Time
	Qty  float64 // + bought, − sold
	Flow float64 // net cash in: + cost of a buy, − proceeds of a sale
}

type PricePoint struct {
	Date  time.Time
	Price float64
}

// SplitEvent multiplies the units held from ExDate on (split 1:5 → 5; bonus 1:1 → 2).
type SplitEvent struct {
	ExDate time.Time
	Factor float64
}

// SeriesPos is one position. Transaction-backed positions use Changes; snapshot (quick entry /
// holdings import) positions use BaseQty + BaseCost and are assumed held for the whole window.
type SeriesPos struct {
	Key      string
	Changes  []QtyChange
	BaseQty  float64 // today's units of a snapshot holding
	BaseCost float64
	Prices   []PricePoint
	Splits   []SplitEvent
}

type SeriesPoint struct {
	Date     time.Time `json:"date"`
	Value    float64   `json:"value"`
	Invested float64   `json:"invested"`
	Flow     float64   `json:"flow"`
	Unpriced int       `json:"unpriced"` // positions held but with no price yet on this date
}

// BuildSeries values every position on every date. A position whose first price comes after it
// was bought enters the series as a flow on its first priced day (so it doesn't look like a gain).
// Prices carry forward over holidays / missing NAV days.
func BuildSeries(pos []SeriesPos, dates []time.Time) []SeriesPoint {
	ds := append([]time.Time(nil), dates...)
	sort.Slice(ds, func(i, j int) bool { return ds[i].Before(ds[j]) })
	out := make([]SeriesPoint, len(ds))
	for i, d := range ds {
		out[i].Date = day(d)
	}
	for _, p := range pos {
		ch := append([]QtyChange(nil), p.Changes...)
		sort.SliceStable(ch, func(i, j int) bool { return ch[i].Date.Before(ch[j].Date) })
		pr := append([]PricePoint(nil), p.Prices...)
		sort.Slice(pr, func(i, j int) bool { return pr[i].Date.Before(pr[j].Date) })
		sp := append([]SplitEvent(nil), p.Splits...)
		sort.Slice(sp, func(i, j int) bool { return sp[i].ExDate.Before(sp[j].ExDate) })

		qty, invested := 0.0, 0.0
		ci, pi, si := 0, 0, 0
		price, hasPrice := 0.0, false
		priced := false // has this position been valued yet (with qty > 0)?
		pendingFlow := 0.0
		for i, d := range out {
			for si < len(sp) && !day(sp[si].ExDate).After(d.Date) {
				if sp[si].Factor > 0 {
					qty *= sp[si].Factor
				}
				si++
			}
			for ci < len(ch) && !day(ch[ci].Date).After(d.Date) {
				qty += ch[ci].Qty
				invested += ch[ci].Flow
				pendingFlow += ch[ci].Flow
				ci++
			}
			for pi < len(pr) && !day(pr[pi].Date).After(d.Date) {
				price, hasPrice = pr[pi].Price, pr[pi].Price > 0
				pi++
			}
			q := qty
			inv := invested
			if p.BaseQty > 0 {
				f := 1.0
				for _, s := range sp {
					if day(s.ExDate).After(d.Date) && s.Factor > 0 {
						f *= s.Factor
					}
				}
				q += p.BaseQty / f
				inv += p.BaseCost
			}
			out[i].Invested += inv
			if q <= 1e-9 {
				if pendingFlow != 0 && priced {
					out[i].Flow += pendingFlow // a full sale: value drops, flow negative
				}
				pendingFlow = 0
				continue
			}
			if !hasPrice {
				out[i].Unpriced++
				continue
			}
			v := q * price
			out[i].Value += v
			if !priced {
				// first valued day: the whole value is "money in", not a return
				out[i].Flow += v
				priced = true
			} else {
				out[i].Flow += pendingFlow
			}
			pendingFlow = 0
		}
	}
	// The first point has nothing before it; its flow is irrelevant for returns.
	for i := range out {
		out[i].Value = round(out[i].Value, 2)
		out[i].Invested = round(out[i].Invested, 2)
		out[i].Flow = round(out[i].Flow, 2)
	}
	return out
}

// ToValuePoints adapts a series for the risk functions.
func ToValuePoints(s []SeriesPoint) []ValuePoint {
	out := make([]ValuePoint, 0, len(s))
	for _, p := range s {
		out = append(out, ValuePoint{Date: p.Date, Value: p.Value, Flow: p.Flow})
	}
	return out
}
