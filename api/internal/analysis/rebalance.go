package analysis

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

// RebalanceBuckets are the asset classes targets can be set for (same keys as the portfolio's
// asset-class allocation).
var RebalanceBuckets = map[string]string{"equity": "Equity", "debt": "Debt", "hybrid": "Hybrid", "gold": "Gold",
	"silver": "Silver", "real_estate": "Real estate", "cash": "Cash", "other": "Other"}

type Target struct {
	Bucket    string  `json:"bucket"`
	TargetPct float64 `json:"targetPct"`
}

// ValidateTargets: known buckets, each 0–100, no duplicates, sum exactly 100 (±0.01). Empty = clear.
func ValidateTargets(ts []Target) error {
	if len(ts) == 0 {
		return nil
	}
	seen := map[string]bool{}
	sum := 0.0
	for _, t := range ts {
		if _, ok := RebalanceBuckets[t.Bucket]; !ok {
			return fmt.Errorf("unknown bucket %q", t.Bucket)
		}
		if seen[t.Bucket] {
			return fmt.Errorf("bucket %q given twice", t.Bucket)
		}
		seen[t.Bucket] = true
		if t.TargetPct < 0 || t.TargetPct > 100 || math.IsNaN(t.TargetPct) {
			return errors.New("each target must be 0–100")
		}
		sum += t.TargetPct
	}
	if math.Abs(sum-100) > 0.01 {
		return fmt.Errorf("targets must add up to 100%% (now %.2f%%)", sum)
	}
	return nil
}

type RebalanceRow struct {
	Bucket      string  `json:"bucket"`
	Label       string  `json:"label"`
	TargetPct   float64 `json:"targetPct"`
	ActualPct   float64 `json:"actualPct"`
	DriftPct    float64 `json:"driftPct"` // actual − target, percentage points
	Actual      float64 `json:"actual"`
	TargetValue float64 `json:"targetValue"`
	Action      string  `json:"action"` // add | trim | ok
	Amount      float64 `json:"amount"` // ₹ to add (positive) or trim (positive)
	AddNew      float64 `json:"addNew"` // share of the new money (add-only plan)
	OutOfBand   bool    `json:"outOfBand"`
}

type RebalanceResult struct {
	Total    float64        `json:"total"`
	NewMoney float64        `json:"newMoney"`
	Rows     []RebalanceRow `json:"rows"`
	MaxDrift float64        `json:"maxDrift"`
	Note     string         `json:"note,omitempty"`
}

// Rebalance compares actual ₹ per bucket with targets. Two plans:
//   - full: add/trim each bucket to its target (sum of adds = sum of trims when newMoney = 0);
//   - add-only: split newMoney across under-weight buckets in proportion to how far each is below
//     its target at the new total (never sells).
//
// Buckets with value but no target are treated as target 0. |drift| < 0.5 pp = "ok".
func Rebalance(targets []Target, actual map[string]float64, newMoney, bandPct float64) RebalanceResult {
	res := RebalanceResult{NewMoney: newMoney, Rows: []RebalanceRow{}}
	tmap := map[string]float64{}
	for _, t := range targets {
		tmap[t.Bucket] = t.TargetPct
	}
	keys := map[string]bool{}
	for k := range tmap {
		keys[k] = true
	}
	for k, v := range actual {
		if v > 0 {
			keys[k] = true
		}
		res.Total += v
	}
	if len(targets) == 0 {
		res.Note = "Set target percentages to see what to add or trim."
	}
	newTotal := res.Total + newMoney
	deficits := map[string]float64{}
	defSum := 0.0
	for k := range keys {
		tv := newTotal * tmap[k] / 100
		if d := tv - actual[k]; d > 0 {
			deficits[k] = d
			defSum += d
		}
	}
	for k := range keys {
		a := actual[k]
		r := RebalanceRow{Bucket: k, Label: RebalanceBuckets[k], TargetPct: tmap[k], Actual: round(a, 2)}
		if r.Label == "" {
			r.Label = k
		}
		r.ActualPct = round(pct(a, res.Total), 2)
		r.DriftPct = round(r.ActualPct-r.TargetPct, 2)
		r.TargetValue = round(newTotal*r.TargetPct/100, 2)
		diff := r.TargetValue - a
		switch {
		case len(targets) == 0 || math.Abs(r.DriftPct) < 0.5 && newMoney == 0:
			r.Action = "ok"
		case diff > 0:
			r.Action, r.Amount = "add", round(diff, 0)
		case diff < 0:
			r.Action, r.Amount = "trim", round(-diff, 0)
		default:
			r.Action = "ok"
		}
		if newMoney > 0 && defSum > 0 {
			share := deficits[k] / defSum * newMoney
			if defSum < newMoney { // more money than gaps: fill gaps, spread the rest by target
				share = deficits[k] + (newMoney-defSum)*tmap[k]/100
			}
			r.AddNew = round(share, 0)
		}
		r.OutOfBand = len(targets) > 0 && math.Abs(r.DriftPct) > bandPct
		if len(targets) > 0 && math.Abs(r.DriftPct) > res.MaxDrift {
			res.MaxDrift = math.Abs(r.DriftPct)
		}
		res.Rows = append(res.Rows, r)
	}
	sort.Slice(res.Rows, func(i, j int) bool {
		if res.Rows[i].TargetPct != res.Rows[j].TargetPct {
			return res.Rows[i].TargetPct > res.Rows[j].TargetPct
		}
		return res.Rows[i].Bucket < res.Rows[j].Bucket
	})
	res.Total = round(res.Total, 2)
	res.MaxDrift = round(res.MaxDrift, 2)
	return res
}

// ---------- "Add buy dates" conversion ----------

type DatedBuy struct {
	Date    time.Time
	Qty     decimal.Decimal
	Price   decimal.Decimal
	Charges decimal.Decimal
}

// ValidateConversion checks the dated buys that replace a quick-entry (qty + avg cost) holding:
// at least one buy, each qty > 0, price ≥ 0, charges ≥ 0, date not in the future and not before
// 1980, and the quantities summing exactly to the holding's quantity.
func ValidateConversion(holdingQty decimal.Decimal, buys []DatedBuy, today time.Time) error {
	if len(buys) == 0 {
		return errors.New("add at least one dated buy")
	}
	if len(buys) > 200 {
		return errors.New("at most 200 buys")
	}
	sum := decimal.Zero
	minDate := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, b := range buys {
		n := i + 1
		if !b.Qty.IsPositive() {
			return fmt.Errorf("buy %d: quantity must be more than 0", n)
		}
		if b.Price.IsNegative() || b.Charges.IsNegative() {
			return fmt.Errorf("buy %d: price and charges cannot be negative", n)
		}
		if b.Date.After(day(today)) {
			return fmt.Errorf("buy %d: date cannot be in the future", n)
		}
		if b.Date.Before(minDate) {
			return fmt.Errorf("buy %d: date is too old", n)
		}
		sum = sum.Add(b.Qty)
	}
	if !sum.Equal(holdingQty) {
		return fmt.Errorf("the buys add up to %s but the holding has %s — they must match", sum.String(), holdingQty.String())
	}
	return nil
}
