package portfolio

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

// Txn kinds that add units (buy side) and remove units (sell side).
var (
	BuyKinds  = map[string]bool{"buy": true, "sip": true, "switch_in": true, "opening": true}
	SellKinds = map[string]bool{"sell": true, "redeem": true, "switch_out": true}
)

// Txn is one portfolio transaction of a single position (one instrument or scheme in one account).
type Txn struct {
	ID      int64
	Date    time.Time
	Kind    string          // buy|sip|sell|redeem|switch_in|switch_out|dividend|bonus|split|opening
	Qty     decimal.Decimal // always positive
	Price   *decimal.Decimal
	Charges decimal.Decimal
	Amount  *decimal.Decimal // gross value (qty*price) when known; dividend amount for dividends
}

// Gross is the stored amount (what was actually paid/received before charges, e.g. a SIP's net amount
// whose units were rounded by the RTA), else qty*price.
func (t Txn) Gross() decimal.Decimal {
	if t.Amount != nil {
		return *t.Amount
	}
	if t.Price != nil {
		return t.Qty.Mul(*t.Price)
	}
	return decimal.Zero
}

// CorpAction is a split or bonus. Ratio convention (corporate_action table): "old : new".
//   - split 1 share -> 5 shares:          RatioFrom=1, RatioTo=5  (factor 5)
//   - bonus 1 new share for every 2 held: RatioFrom=2, RatioTo=1  (+0.5 per share held)
type CorpAction struct {
	ID        int64
	Kind      string // split | bonus
	ExDate    time.Time
	RatioFrom decimal.Decimal
	RatioTo   decimal.Decimal
}

func (c CorpAction) valid() bool {
	return (c.Kind == "split" || c.Kind == "bonus") && c.RatioFrom.IsPositive() && c.RatioTo.IsPositive()
}

// QtyFactor is the multiplier applied to a holding's quantity (split: to/from; bonus: (from+to)/from).
func (c CorpAction) QtyFactor() decimal.Decimal {
	if !c.valid() {
		return decimal.NewFromInt(1)
	}
	if c.Kind == "split" {
		return c.RatioTo.Div(c.RatioFrom)
	}
	return c.RatioFrom.Add(c.RatioTo).Div(c.RatioFrom)
}

// Lot is an open FIFO tax lot.
type Lot struct {
	BuyTxnID    *int64
	BuyDate     time.Time
	Qty         decimal.Decimal
	CostPerUnit decimal.Decimal
	Bonus       bool // created by a bonus issue (cost 0, acquired on ex-date)
}

// Result of replaying a position's transactions.
type Result struct {
	Lots     []Lot
	Qty      decimal.Decimal
	AvgCost  decimal.Decimal // weighted average cost of open lots
	Invested decimal.Decimal // sum of open lot cost
	Realised decimal.Decimal // FIFO realised P&L on sells + dividends received
	Flows    []Flow          // cash flows for XIRR (excluding today's value)
}

// OversellError: a sell/redeem is larger than the units held at that date.
type OversellError struct {
	Date      time.Time
	Requested decimal.Decimal
	Held      decimal.Decimal
}

func (e *OversellError) Error() string {
	return fmt.Sprintf("sell of %s on %s is more than the %s units held then",
		e.Requested.String(), e.Date.Format("2006-01-02"), e.Held.String())
}

var ErrBadTxn = errors.New("invalid transaction")

const unitScale = 6

// Recompute replays txns in date order with FIFO lots and applies split/bonus actions whose ex-date
// falls after the lot's buy date. Corporate actions on a date apply before that day's trades.
func Recompute(txns []Txn, cas []CorpAction) (Result, error) {
	ts := append([]Txn(nil), txns...)
	sort.SliceStable(ts, func(i, j int) bool {
		if !ts[i].Date.Equal(ts[j].Date) {
			return ts[i].Date.Before(ts[j].Date)
		}
		// buys before sells on the same day, then by id
		bi, bj := BuyKinds[ts[i].Kind], BuyKinds[ts[j].Kind]
		if bi != bj {
			return bi
		}
		return ts[i].ID < ts[j].ID
	})
	acts := make([]CorpAction, 0, len(cas))
	for _, c := range cas {
		if c.valid() {
			acts = append(acts, c)
		}
	}
	sort.SliceStable(acts, func(i, j int) bool { return acts[i].ExDate.Before(acts[j].ExDate) })

	var res Result
	var lots []Lot
	ai := 0
	applyUntil := func(d time.Time, inclusive bool) {
		for ai < len(acts) && (acts[ai].ExDate.Before(d) || (inclusive && acts[ai].ExDate.Equal(d))) {
			lots = applyAction(lots, acts[ai])
			ai++
		}
	}

	for _, t := range ts {
		applyUntil(t.Date, true)
		if t.Qty.IsNegative() || (t.Price != nil && t.Price.IsNegative()) || t.Charges.IsNegative() {
			return res, fmt.Errorf("%w: negative values on %s", ErrBadTxn, t.Date.Format("2006-01-02"))
		}
		id := t.ID
		switch {
		case BuyKinds[t.Kind]:
			if !t.Qty.IsPositive() {
				return res, fmt.Errorf("%w: quantity must be > 0", ErrBadTxn)
			}
			cost := t.Gross().Add(t.Charges)
			lots = append(lots, Lot{BuyTxnID: &id, BuyDate: t.Date, Qty: t.Qty, CostPerUnit: cost.Div(t.Qty)})
			res.Flows = append(res.Flows, Flow{Date: t.Date, Amount: -cost.InexactFloat64()})
		case t.Kind == "bonus":
			if t.Qty.IsPositive() {
				lots = append(lots, Lot{BuyTxnID: &id, BuyDate: t.Date, Qty: t.Qty, CostPerUnit: decimal.Zero, Bonus: true})
			}
		case SellKinds[t.Kind]:
			held := sumQty(lots)
			if t.Qty.GreaterThan(held.Add(decimal.New(1, -unitScale))) {
				return res, &OversellError{Date: t.Date, Requested: t.Qty, Held: held}
			}
			proceeds := t.Gross().Sub(t.Charges)
			var cost decimal.Decimal
			lots, cost = consumeFIFO(lots, t.Qty)
			res.Realised = res.Realised.Add(proceeds.Sub(cost))
			res.Flows = append(res.Flows, Flow{Date: t.Date, Amount: proceeds.InexactFloat64()})
		case t.Kind == "dividend":
			amt := t.Gross()
			res.Realised = res.Realised.Add(amt)
			if amt.IsPositive() {
				res.Flows = append(res.Flows, Flow{Date: t.Date, Amount: amt.InexactFloat64()})
			}
		case t.Kind == "split":
			// informational row from an import; the corporate_action table drives the adjustment
		default:
			return res, fmt.Errorf("%w: unknown kind %q", ErrBadTxn, t.Kind)
		}
	}
	// Actions after the last trade (up to whatever the caller passed, normally ex_date <= today).
	applyUntil(time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), true)

	res.Lots = lots
	res.Qty = sumQty(lots)
	for _, l := range lots {
		res.Invested = res.Invested.Add(l.Qty.Mul(l.CostPerUnit))
	}
	if res.Qty.IsPositive() {
		res.AvgCost = res.Invested.Div(res.Qty).Round(unitScale)
	}
	res.Invested = res.Invested.Round(2)
	res.Realised = res.Realised.Round(2)
	return res, nil
}

func sumQty(lots []Lot) decimal.Decimal {
	s := decimal.Zero
	for _, l := range lots {
		s = s.Add(l.Qty)
	}
	return s
}

// consumeFIFO removes qty from the oldest lots and returns the remaining lots and the cost removed.
func consumeFIFO(lots []Lot, qty decimal.Decimal) ([]Lot, decimal.Decimal) {
	cost := decimal.Zero
	out := lots[:0:0]
	for _, l := range lots {
		if qty.IsPositive() {
			take := decimal.Min(qty, l.Qty)
			cost = cost.Add(take.Mul(l.CostPerUnit))
			qty = qty.Sub(take)
			l.Qty = l.Qty.Sub(take)
		}
		if l.Qty.GreaterThan(decimal.New(1, -unitScale)) {
			out = append(out, l)
		}
	}
	return out, cost
}

// applyAction adjusts open lots bought before the ex-date.
func applyAction(lots []Lot, c CorpAction) []Lot {
	switch c.Kind {
	case "split":
		f := c.QtyFactor()
		for i := range lots {
			if lots[i].BuyDate.Before(c.ExDate) {
				lots[i].Qty = lots[i].Qty.Mul(f)
				lots[i].CostPerUnit = lots[i].CostPerUnit.Div(f).Round(unitScale)
			}
		}
	case "bonus":
		held := decimal.Zero
		for _, l := range lots {
			if l.BuyDate.Before(c.ExDate) {
				held = held.Add(l.Qty)
			}
		}
		// Fractional bonus entitlements are paid in cash, so only whole shares are allotted.
		extra := held.Mul(c.RatioTo).Div(c.RatioFrom).Floor()
		if extra.IsPositive() {
			lots = append(lots, Lot{BuyDate: c.ExDate, Qty: extra, CostPerUnit: decimal.Zero, Bonus: true})
		}
	}
	return lots
}

// AdjustSnapshot applies a split/bonus to a holding known only by qty + avg cost (quick entry / holdings import).
// Total cost is unchanged; quantity grows by the factor (bonus rounds the extra shares down).
func AdjustSnapshot(qty, avgCost decimal.Decimal, c CorpAction) (decimal.Decimal, decimal.Decimal) {
	if !c.valid() || !qty.IsPositive() {
		return qty, avgCost
	}
	total := qty.Mul(avgCost)
	var newQty decimal.Decimal
	if c.Kind == "split" {
		newQty = qty.Mul(c.QtyFactor())
	} else {
		newQty = qty.Add(qty.Mul(c.RatioTo).Div(c.RatioFrom).Floor())
	}
	return newQty, total.Div(newQty).Round(unitScale)
}
