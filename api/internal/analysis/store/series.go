package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"prebell/api/internal/analysis"
	"prebell/api/internal/portfolio"
	"prebell/api/internal/portfoliodb"
)

// BenchmarkCode is the index the risk metrics compare against.
const BenchmarkCode = "NIFTY50"

var buyKinds = portfolio.BuyKinds
var sellKinds = portfolio.SellKinds

// TradingDates are NIFTY 50 trading days in [from, to].
func (s *Store) TradingDates(ctx context.Context, from, to time.Time) ([]time.Time, error) {
	rows, err := s.Pool.Query(ctx, `select trade_date from index_value where index_code = $1 and trade_date between $2 and $3 order by trade_date`,
		BenchmarkCode, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var d time.Time
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Benchmark is the NIFTY 50 close series in [from, to].
func (s *Store) Benchmark(ctx context.Context, from, to time.Time) ([]analysis.ValuePoint, error) {
	rows, err := s.Pool.Query(ctx, `select trade_date, close::float8 from index_value where index_code = $1 and trade_date between $2 and $3 order by trade_date`,
		BenchmarkCode, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []analysis.ValuePoint
	for rows.Next() {
		var p analysis.ValuePoint
		if err := rows.Scan(&p.Date, &p.Value); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Series rebuilds the user's daily value from transactions / snapshot holdings and price history.
// Snapshot holdings (no dated transactions) are assumed held for the whole window.
func (s *Store) Series(ctx context.Context, user uuid.UUID, from, to time.Time) ([]analysis.SeriesPoint, error) {
	dates, err := s.TradingDates(ctx, from, to)
	if err != nil || len(dates) == 0 {
		return nil, err
	}
	pos := map[string]*analysis.SeriesPos{}
	get := func(instr *int64, scheme *int32) *analysis.SeriesPos {
		k := ""
		if instr != nil {
			k = "i:" + strconv.FormatInt(*instr, 10)
		} else {
			k = "s:" + strconv.Itoa(int(*scheme))
		}
		if pos[k] == nil {
			pos[k] = &analysis.SeriesPos{Key: k}
		}
		return pos[k]
	}

	rows, err := s.Pool.Query(ctx, `select instrument_id, scheme_code, txn_date, kind, qty::float8,
		coalesce(amount, qty * price, 0)::float8, charges::float8
		from portfolio_txn where user_id = $1 and txn_date <= $2 order by txn_date, id`, user, to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var instr *int64
		var scheme *int32
		var d time.Time
		var kind string
		var qty, gross, charges float64
		if err := rows.Scan(&instr, &scheme, &d, &kind, &qty, &gross, &charges); err != nil {
			rows.Close()
			return nil, err
		}
		p := get(instr, scheme)
		switch {
		case buyKinds[kind]:
			p.Changes = append(p.Changes, analysis.QtyChange{Date: d, Qty: qty, Flow: gross + charges})
		case sellKinds[kind]:
			p.Changes = append(p.Changes, analysis.QtyChange{Date: d, Qty: -qty, Flow: -(gross - charges)})
		case kind == "bonus":
			p.Changes = append(p.Changes, analysis.QtyChange{Date: d, Qty: qty})
		case kind == "dividend":
			p.Changes = append(p.Changes, analysis.QtyChange{Date: d, Flow: -gross}) // cash paid out = return
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Snapshot holdings: open positions with no transactions in their account.
	rows, err = s.Pool.Query(ctx, `select h.instrument_id, h.scheme_code, h.qty::float8, (h.qty * h.avg_cost)::float8
		from holding h where h.user_id = $1 and h.qty > 0 and not exists (
		  select 1 from portfolio_txn t where t.account_id = h.account_id
		    and t.instrument_id is not distinct from h.instrument_id and t.scheme_code is not distinct from h.scheme_code)`, user)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var instr *int64
		var scheme *int32
		var q, cost float64
		if err := rows.Scan(&instr, &scheme, &q, &cost); err != nil {
			rows.Close()
			return nil, err
		}
		p := get(instr, scheme)
		p.BaseQty += q
		p.BaseCost += cost
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(pos) == 0 {
		return nil, nil
	}

	var instrIDs []int64
	var codes []int32
	for k := range pos {
		if k[0] == 'i' {
			id, _ := strconv.ParseInt(k[2:], 10, 64)
			instrIDs = append(instrIDs, id)
		} else {
			c, _ := strconv.Atoi(k[2:])
			codes = append(codes, int32(c))
		}
	}
	priceFrom := from.AddDate(0, 0, -15)
	rows, err = s.Pool.Query(ctx, `select 'i:' || instrument_id, trade_date, close::float8 from price_daily
		where instrument_id = any($1::bigint[]) and trade_date between $2 and $3
		union all
		select 's:' || scheme_code, nav_date, nav::float8 from mf_nav where scheme_code = any($4::int[]) and nav_date between $2 and $3
		union all
		select 's:' || scheme_code, latest_nav_date, latest_nav::float8 from mf_scheme
		where scheme_code = any($4::int[]) and latest_nav is not null and latest_nav_date between $2 and $3`,
		instrIDs, priceFrom, to, codes)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		var pp analysis.PricePoint
		if err := rows.Scan(&k, &pp.Date, &pp.Price); err != nil {
			rows.Close()
			return nil, err
		}
		if p := pos[k]; p != nil {
			p.Prices = append(p.Prices, pp)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.Pool.Query(ctx, `select instrument_id, kind, ex_date, ratio_from, ratio_to from corporate_action
		where kind in ('split','bonus') and instrument_id = any($1::bigint[]) and ex_date <= $2
		  and ratio_from > 0 and ratio_to > 0`, instrIDs, to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var c portfolio.CorpAction
		if err := rows.Scan(&id, &c.Kind, &c.ExDate, &c.RatioFrom, &c.RatioTo); err != nil {
			rows.Close()
			return nil, err
		}
		if p := pos["i:"+strconv.FormatInt(id, 10)]; p != nil {
			p.Splits = append(p.Splits, analysis.SplitEvent{ExDate: c.ExDate, Factor: c.QtyFactor().InexactFloat64()})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	list := make([]analysis.SeriesPos, 0, len(pos))
	for _, p := range pos {
		list = append(list, *p)
	}
	return analysis.BuildSeries(list, dates), nil
}

// ---------- snapshots ----------

// Backfill writes portfolio_snapshot rows for the last `days` calendar days from the rebuilt series.
// Rows written by the nightly job (breakdown.backfilled absent) are never overwritten.
func (s *Store) Backfill(ctx context.Context, user uuid.UUID, days int) (int, error) {
	to := s.Today()
	series, err := s.Series(ctx, user, to.AddDate(0, 0, -days), to)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range series {
		if p.Value <= 0 && p.Invested <= 0 {
			continue
		}
		b, _ := json.Marshal(map[string]any{"backfilled": true, "flow": p.Flow, "unpriced": p.Unpriced})
		tag, err := s.Pool.Exec(ctx, `insert into portfolio_snapshot (user_id, snapshot_date, total_value, invested, breakdown)
			values ($1, $2, $3, $4, $5)
			on conflict (user_id, snapshot_date) do update set total_value = excluded.total_value, invested = excluded.invested,
			  breakdown = excluded.breakdown
			where portfolio_snapshot.breakdown->>'backfilled' = 'true'`,
			user, p.Date, decimal.NewFromFloat(p.Value).Round(2), decimal.NewFromFloat(p.Invested).Round(2), b)
		if err != nil {
			return n, err
		}
		n += int(tag.RowsAffected())
	}
	return n, nil
}

// WriteLiveSnapshot stores tonight's snapshot from the Phase 2 overview (value incl. other assets,
// invested, day P&L, XIRR, allocation) plus the day's net flow for flow-adjusted returns.
func (s *Store) WriteLiveSnapshot(ctx context.Context, user uuid.UUID) error {
	ov, err := portfoliodb.BuildOverview(ctx, s.Q, user, s.Loc)
	if err != nil {
		return err
	}
	today := s.Today()
	var flow float64
	if err := s.Pool.QueryRow(ctx, `select coalesce(sum(case
		  when kind in ('buy','sip','switch_in','opening') then coalesce(amount, qty*price, 0) + charges
		  when kind in ('sell','redeem','switch_out') then -(coalesce(amount, qty*price, 0) - charges)
		  when kind = 'dividend' then -coalesce(amount, 0) else 0 end), 0)::float8
		from portfolio_txn where user_id = $1 and txn_date = $2`, user, today).Scan(&flow); err != nil {
		return err
	}
	// Market holdings only for the return series (other assets are revalued irregularly).
	market := ov.ByType["stocks"].Value.Add(ov.ByType["mf"].Value)
	breakdown := map[string]any{
		"flow": flow, "marketValue": market, "byType": ov.ByType, "allocation": ov.Allocation, "counts": ov.Counts,
	}
	b, err := json.Marshal(breakdown)
	if err != nil {
		return err
	}
	var x *decimal.Decimal
	if ov.XIRR != nil && !math.IsNaN(*ov.XIRR) && math.Abs(*ov.XIRR) < 1000 {
		v := decimal.NewFromFloat(*ov.XIRR * 100).Round(4)
		x = &v
	}
	_, err = s.Pool.Exec(ctx, `insert into portfolio_snapshot (user_id, snapshot_date, total_value, invested, day_pnl, xirr, breakdown)
		values ($1, $2, $3, $4, $5, $6, $7)
		on conflict (user_id, snapshot_date) do update set total_value = excluded.total_value, invested = excluded.invested,
		  day_pnl = excluded.day_pnl, xirr = excluded.xirr, breakdown = excluded.breakdown`,
		user, today, ov.Totals.Value, ov.Totals.Invested, ov.Totals.DayChange, x, b)
	return err
}

type SnapshotRow struct {
	Date       string           `json:"date"`
	Value      decimal.Decimal  `json:"value"`
	Invested   decimal.Decimal  `json:"invested"`
	DayPnL     *decimal.Decimal `json:"dayPnl"`
	XIRRPct    *decimal.Decimal `json:"xirrPct"`
	Flow       float64          `json:"flow"`
	Backfilled bool             `json:"backfilled"`
	Market     *float64         `json:"marketValue,omitempty"`
}

// Snapshots returns the stored rows since `from`, oldest first.
func (s *Store) Snapshots(ctx context.Context, user uuid.UUID, from time.Time) ([]SnapshotRow, error) {
	rows, err := s.Pool.Query(ctx, `select snapshot_date, total_value, invested, day_pnl, xirr,
		coalesce((breakdown->>'flow')::float8, 0), coalesce(breakdown->>'backfilled', '') = 'true', (breakdown->>'marketValue')::float8
		from portfolio_snapshot where user_id = $1 and snapshot_date >= $2 order by snapshot_date`, user, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotRow{}
	for rows.Next() {
		var r SnapshotRow
		var d time.Time
		if err := rows.Scan(&d, &r.Value, &r.Invested, &r.DayPnL, &r.XIRRPct, &r.Flow, &r.Backfilled, &r.Market); err != nil {
			return nil, err
		}
		r.Date = d.Format("2006-01-02")
		out = append(out, r)
	}
	return out, rows.Err()
}

// RiskSeries turns stored snapshots into value points for the risk maths (market holdings value when
// the nightly job recorded it — other assets are revalued irregularly and would distort daily returns).
func RiskSeries(rows []SnapshotRow) []analysis.ValuePoint {
	out := make([]analysis.ValuePoint, 0, len(rows))
	for _, r := range rows {
		d, _ := time.Parse("2006-01-02", r.Date)
		v := r.Value.InexactFloat64()
		if r.Market != nil {
			v = *r.Market
		}
		out = append(out, analysis.ValuePoint{Date: d, Value: v, Flow: r.Flow})
	}
	return out
}

// EnsureHistory backfills when the user has fewer than minRows snapshots in the window.
func (s *Store) EnsureHistory(ctx context.Context, user uuid.UUID, days, minRows int) error {
	var n int
	if err := s.Pool.QueryRow(ctx, `select count(*) from portfolio_snapshot where user_id = $1 and snapshot_date >= $2`,
		user, s.Today().AddDate(0, 0, -days)).Scan(&n); err != nil {
		return err
	}
	if n >= minRows {
		return nil
	}
	_, err := s.Backfill(ctx, user, days)
	if err != nil {
		return fmt.Errorf("backfill: %w", err)
	}
	return nil
}

var _ = portfoliodb.Today
