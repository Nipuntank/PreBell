package impact

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/portfoliodb"
)

// LoadSnapshots reads the stock check for several instruments in one query: latest PreBell score and
// its components (score_daily), latest live signal and buy zone (signal_daily), price (quote_latest when
// ≤ 1 day old, else the last close), 52-week range (instrument_stat), 200-DMA / trend (technical_daily)
// and P/E vs its 5y and sector medians (valuation_daily).
func LoadSnapshots(ctx context.Context, pool *pgxpool.Pool, ids []int64) (map[int64]Snapshot, error) {
	out := map[int64]Snapshot{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx, `
		select i.id,
		       sc.total::float8, sc.quality::float8, sc.value::float8, sc.growth::float8, sc.momentum::float8,
		       sg.signal, sg.buy_zone_low::float8, sg.buy_zone_high::float8,
		       coalesce(case when q.quoted_at > now() - interval '1 day' then q.ltp end, st.close, va.price)::float8,
		       st.high_52w::float8, st.low_52w::float8,
		       te.dma200::float8, te.trend,
		       va.pe::float8, va.pe_5y_median::float8, va.sector_pe_median::float8
		from instrument i
		left join lateral (select * from score_daily s where s.instrument_id = i.id and s.total is not null
		                   order by s.score_date desc limit 1) sc on true
		left join lateral (select * from signal_daily s where s.instrument_id = i.id and not s.is_backfill
		                   order by s.signal_date desc limit 1) sg on true
		left join quote_latest q on q.instrument_id = i.id
		left join lateral (select * from instrument_stat s where s.instrument_id = i.id order by s.trade_date desc limit 1) st on true
		left join lateral (select * from technical_daily t where t.instrument_id = i.id order by t.trade_date desc limit 1) te on true
		left join lateral (select * from valuation_daily v where v.instrument_id = i.id order by v.val_date desc limit 1) va on true
		where i.id = any($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var s Snapshot
		var sig, trend *string
		if err := rows.Scan(&id, &s.ScoreTotal, &s.Quality, &s.Value, &s.Growth, &s.Momentum, &sig, &s.BuyLow, &s.BuyHigh,
			&s.Price, &s.High52, &s.Low52, &s.DMA200, &trend, &s.PE, &s.PE5y, &s.SectorPE); err != nil {
			return nil, err
		}
		s.Signal, s.Trend = deref(sig), deref(trend)
		out[id] = s
	}
	return out, rows.Err()
}

// LoadSnapshot is LoadSnapshots for one instrument (a zero Snapshot when nothing is known).
func LoadSnapshot(ctx context.Context, pool *pgxpool.Pool, instrumentID int64) (Snapshot, error) {
	m, err := LoadSnapshots(ctx, pool, []int64{instrumentID})
	return m[instrumentID], err
}

// LoadPositions values the user's holdings the same way the portfolio page does (portfoliodb.LoadHoldings)
// and returns, per instrument, the P&L % on cost and the weight in the valued holdings (accounts summed).
func LoadPositions(ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, loc *time.Location) (map[int64]Position, error) {
	hs, err := portfoliodb.LoadHoldings(ctx, db.New(pool), userID, loc)
	if err != nil {
		return nil, err
	}
	type agg struct {
		invested, value, weight decimal.Decimal
		missing                 bool
	}
	sums := map[int64]*agg{}
	for _, h := range hs {
		if h.InstrumentID == nil {
			continue
		}
		a := sums[*h.InstrumentID]
		if a == nil {
			a = &agg{}
			sums[*h.InstrumentID] = a
		}
		a.invested, a.value, a.weight = a.invested.Add(h.Invested), a.value.Add(h.Value), a.weight.Add(h.Weight)
		a.missing = a.missing || h.PriceMissing
	}
	out := map[int64]Position{}
	for id, a := range sums {
		var p Position
		if w := a.weight.InexactFloat64(); a.value.IsPositive() {
			p.WeightPct = &w
		}
		if !a.missing && a.invested.IsPositive() {
			v := a.value.Sub(a.invested).Div(a.invested).Mul(decimal.NewFromInt(100)).InexactFloat64()
			p.PnLPct = &v
		}
		out[id] = p
	}
	return out, nil
}

// Relation: held (qty > 0 in any account), starred, or "" when the user does neither.
func Relation(ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, instrumentID int64) (string, error) {
	var held, starred bool
	err := pool.QueryRow(ctx, `select exists(select 1 from holding where user_id = $1 and instrument_id = $2 and qty > 0),
		exists(select 1 from star where user_id = $1 and instrument_id = $2)`, userID, instrumentID).Scan(&held, &starred)
	switch {
	case err != nil:
		return "", err
	case held:
		return RelHeld, nil
	case starred:
		return RelStarred, nil
	}
	return "", nil
}

// AdviseUser fills in the stock snapshot and (for a holder) the position, then applies Advise. in carries
// the news part (direction, size, confidence score, watch) and the relation; snap may be passed when the
// caller already loaded it (one snapshot per stock, shared by its recipients).
func AdviseUser(ctx context.Context, pool *pgxpool.Pool, loc *time.Location, userID uuid.UUID, instrumentID int64,
	in AdviceInputs, snap *Snapshot) (Advice, error) {
	if snap != nil {
		in.Stock = *snap
	} else {
		s, err := LoadSnapshot(ctx, pool, instrumentID)
		if err != nil {
			return Advice{}, err
		}
		in.Stock = s
	}
	if in.Relation == RelHeld {
		ps, err := LoadPositions(ctx, pool, userID, loc)
		if err != nil {
			return Advice{}, err
		}
		in.Position = ps[instrumentID]
	}
	return Advise(in), nil
}
