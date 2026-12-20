// Package store loads what internal/analysis needs from Postgres and writes Phase 6 results
// (snapshots, saved screens, weekly brief rows, alert_event notices). Every per-user function takes
// the user id and filters by it.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/analysis"
	"prebell/api/internal/db"
	"prebell/api/internal/portfoliodb"
)

type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type Store struct {
	Pool *pgxpool.Pool
	Q    *db.Queries
	Loc  *time.Location
	// Only, when non-empty, limits the all-users loops (UsersWithHoldings, DailyScreenAlerts) to these
	// users. DB tests set it so a run never touches another user's rows; the jobs leave it nil.
	Only []uuid.UUID
}

func New(pool *pgxpool.Pool, q *db.Queries, loc *time.Location) *Store {
	return &Store{Pool: pool, Q: q, Loc: loc}
}

func (s *Store) Today() time.Time { return portfoliodb.Today(s.Loc) }

func dateOf(d pgtype.Date) time.Time { return portfoliodb.FromDate(d) }

func f(d pgtype.Numeric) float64 {
	if !d.Valid {
		return 0
	}
	v, _ := d.Float64Value()
	return v.Float64
}

// ---------- prefs ----------

func (s *Store) Prefs(ctx context.Context, user uuid.UUID) (analysis.Prefs, error) {
	var raw []byte
	err := s.Pool.QueryRow(ctx, `select analysis_prefs from profile where user_id = $1`, user).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return analysis.DefaultPrefs(), nil
	}
	if err != nil {
		return analysis.DefaultPrefs(), err
	}
	return analysis.ParsePrefs(raw), nil
}

func (s *Store) SavePrefs(ctx context.Context, user uuid.UUID, p analysis.Prefs) error {
	b, _ := json.Marshal(p)
	_, err := s.Pool.Exec(ctx, `insert into profile (user_id, analysis_prefs) values ($1, $2)
		on conflict (user_id) do update set analysis_prefs = excluded.analysis_prefs`, user, b)
	return err
}

// UsersWithHoldings lists users with at least one open holding or manual asset.
func (s *Store) UsersWithHoldings(ctx context.Context) ([]uuid.UUID, error) {
	const q = `select distinct u.id from app_user u
		where u.is_active and (exists (select 1 from holding h where h.user_id = u.id and h.qty > 0)
		   or exists (select 1 from asset_manual a where a.user_id = u.id))`
	var rows pgx.Rows
	var err error
	if len(s.Only) > 0 {
		rows, err = s.Pool.Query(ctx, q+` and u.id = any($1)`, s.Only)
	} else {
		rows, err = s.Pool.Query(ctx, q)
	}
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// ---------- positions + look-through ----------

// Positions values the user's holdings (Phase 2 valuation) and attaches each fund's latest monthly
// portfolio. Funds are merged per scheme across accounts (one row per fund).
func (s *Store) Positions(ctx context.Context, user uuid.UUID) ([]analysis.Position, []portfoliodb.HoldingView, error) {
	hs, err := portfoliodb.LoadHoldings(ctx, s.Q, user, s.Loc)
	if err != nil {
		return nil, nil, err
	}
	var codes []int32
	for _, h := range hs {
		if h.SchemeCode != nil {
			codes = append(codes, *h.SchemeCode)
		}
	}
	fh, asOf, err := s.FundHoldings(ctx, codes)
	if err != nil {
		return nil, nil, err
	}
	var out []analysis.Position
	fundIdx := map[int32]int{}
	for _, h := range hs {
		v := h.Value.InexactFloat64()
		if h.SchemeCode != nil {
			if i, ok := fundIdx[*h.SchemeCode]; ok {
				out[i].Value += v
				continue
			}
			fundIdx[*h.SchemeCode] = len(out)
			out = append(out, analysis.Position{Name: h.Name, SchemeCode: *h.SchemeCode, Value: v, AssetClass: h.AssetClass,
				AssetType: "mf", IsFund: true, Holdings: fh[*h.SchemeCode], PortfolioAsOf: asOf[*h.SchemeCode]})
			continue
		}
		p := analysis.Position{Name: h.Name, Value: v, AssetClass: h.AssetClass, AssetType: h.AssetType}
		if h.InstrumentID != nil {
			p.InstrumentID = *h.InstrumentID
		}
		if h.Symbol != nil {
			p.Symbol = *h.Symbol
		}
		if h.ISIN != nil {
			p.ISIN = *h.ISIN
		}
		if h.Sector != nil {
			p.Sector = *h.Sector
		}
		if h.McapBucket != nil {
			p.Mcap = *h.McapBucket
		}
		out = append(out, p)
	}
	return out, hs, nil
}

// FundHoldings loads the latest disclosed month per scheme (instrument sector/mcap preferred over the
// AMC's own industry label so look-through sectors line up with direct holdings).
func (s *Store) FundHoldings(ctx context.Context, codes []int32) (map[int32][]analysis.FundHolding, map[int32]string, error) {
	out := map[int32][]analysis.FundHolding{}
	asOf := map[int32]string{}
	if len(codes) == 0 {
		return out, asOf, nil
	}
	rows, err := s.Pool.Query(ctx, `
		with latest as (
		  select scheme_code, max(as_of_month) as m from mf_holding where scheme_code = any($1::int[]) group by scheme_code
		)
		select h.scheme_code, h.as_of_month, coalesce(h.instrument_id, 0), coalesce(i.nse_symbol, ''), h.security_name,
		       coalesce(h.isin, ''), h.weight_pct::float8, h.asset_type, coalesce(i.sector, h.sector, ''), coalesce(i.mcap_bucket, '')
		from mf_holding h
		join latest l on l.scheme_code = h.scheme_code and l.m = h.as_of_month
		left join instrument i on i.id = h.instrument_id
		order by h.scheme_code, h.weight_pct desc`, codes)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var code int32
		var m time.Time
		var x analysis.FundHolding
		if err := rows.Scan(&code, &m, &x.InstrumentID, &x.Symbol, &x.Name, &x.ISIN, &x.WeightPct, &x.AssetType, &x.Sector, &x.Mcap); err != nil {
			return nil, nil, err
		}
		out[code] = append(out[code], x)
		asOf[code] = m.Format("2006-01")
	}
	return out, asOf, rows.Err()
}

// Funds returns only the fund positions (for the overlap matrix), largest first.
func Funds(ps []analysis.Position) []analysis.Position {
	var out []analysis.Position
	for _, p := range ps {
		if p.IsFund {
			out = append(out, p)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Value > out[j-1].Value; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
