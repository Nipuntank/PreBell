package store

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/analysis"
	"prebell/api/internal/portfoliodb"
)

// ---------- Regular vs Direct ----------

// CostGrowthPct is the assumed yearly fund return for the 10-year cost projection.
const CostGrowthPct = 12.0

type CostResult struct {
	Rows        []analysis.CostRow `json:"rows"`
	YearlyExtra float64            `json:"yearlyExtra"`
	TenYear     float64            `json:"tenYearExtra"`
	DirectCount int                `json:"directCount"`
	GrowthPct   float64            `json:"growthPct"`
	Funds       []FundCost         `json:"funds"` // every held fund with its TER
}

type FundCost struct {
	SchemeCode int32    `json:"schemeCode"`
	Name       string   `json:"name"`
	Plan       string   `json:"plan"`
	TER        *float64 `json:"ter"`
	Value      float64  `json:"value"`
	YearlyCost *float64 `json:"yearlyCost"`
}

func (s *Store) CostCheck(ctx context.Context, hs []portfoliodb.HoldingView) (CostResult, error) {
	res := CostResult{Rows: []analysis.CostRow{}, Funds: []FundCost{}, GrowthPct: CostGrowthPct}
	values := map[int32]float64{}
	var codes []int32
	for _, h := range hs {
		if h.SchemeCode == nil {
			continue
		}
		if _, ok := values[*h.SchemeCode]; !ok {
			codes = append(codes, *h.SchemeCode)
		}
		values[*h.SchemeCode] += h.Value.InexactFloat64()
	}
	if len(codes) == 0 {
		return res, nil
	}
	held, err := s.schemes(ctx, `where scheme_code = any($1::int[])`, codes)
	if err != nil {
		return res, err
	}
	amcs := map[string]bool{}
	for _, sc := range held {
		amcs[sc.AMC] = true
	}
	var amcList []string
	for a := range amcs {
		amcList = append(amcList, a)
	}
	cands, err := s.schemes(ctx, `where plan = 'direct' and amc = any($1::text[])`, amcList)
	if err != nil {
		return res, err
	}
	// index candidates by normalised name for speed
	byName := map[string][]analysis.Scheme{}
	for _, c := range cands {
		k := analysis.NormalizeFundName(c.Name)
		byName[k] = append(byName[k], c)
	}
	for _, sc := range held {
		v := values[sc.Code]
		fc := FundCost{SchemeCode: sc.Code, Name: sc.Name, Plan: sc.Plan, TER: sc.TER, Value: v}
		if sc.TER != nil {
			y := v * *sc.TER / 100
			y = float64(int64(y + 0.5))
			fc.YearlyCost = &y
		}
		res.Funds = append(res.Funds, fc)
		if sc.Plan != "regular" {
			res.DirectCount++
			continue
		}
		twin := analysis.FindDirectTwin(sc, byName[analysis.NormalizeFundName(sc.Name)])
		row := analysis.CostCheck(sc, v, twin, CostGrowthPct)
		if row.YearlyExtra != nil {
			res.YearlyExtra += *row.YearlyExtra
			res.TenYear += *row.TenYearExtra
		}
		res.Rows = append(res.Rows, row)
	}
	return res, nil
}

func (s *Store) schemes(ctx context.Context, where string, arg any) ([]analysis.Scheme, error) {
	rows, err := s.Pool.Query(ctx, `select scheme_code, name, coalesce(amc, ''), coalesce(plan, ''), coalesce(option_type, ''),
		expense_ratio::float8, is_active from mf_scheme `+where, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []analysis.Scheme
	for rows.Next() {
		var sc analysis.Scheme
		if err := rows.Scan(&sc.Code, &sc.Name, &sc.AMC, &sc.Plan, &sc.Option, &sc.TER, &sc.Active); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// ---------- SIP tracker ----------

type SIPRow struct {
	SchemeCode  int32  `json:"schemeCode"`
	Name        string `json:"name"`
	AccountID   int64  `json:"accountId"`
	AccountName string `json:"accountLabel"`
	*analysis.SIPStatus
}

// SIPs groups the user's 'sip' transactions per fund + account and runs the tracker on each.
func (s *Store) SIPs(ctx context.Context, user uuid.UUID) ([]SIPRow, error) {
	rows, err := s.Pool.Query(ctx, `select t.scheme_code, m.name, t.account_id, a.label, t.txn_date,
		coalesce(t.amount, t.qty * t.price, 0)::float8 + t.charges::float8, coalesce(t.external_id, '')
		from portfolio_txn t join mf_scheme m on m.scheme_code = t.scheme_code join account a on a.id = t.account_id
		where t.user_id = $1 and t.kind = 'sip' and t.scheme_code is not null
		order by t.scheme_code, t.account_id, t.txn_date`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type key struct {
		code int32
		acc  int64
	}
	groups := map[key][]analysis.SIPTxn{}
	meta := map[key][2]string{}
	var order []key
	for rows.Next() {
		var k key
		var name, label, ext string
		var d time.Time
		var amt float64
		if err := rows.Scan(&k.code, &name, &k.acc, &label, &d, &amt, &ext); err != nil {
			return nil, err
		}
		tx := analysis.SIPTxn{Date: d, Amount: amt}
		// sip_generator rows carry the SIP date: "sip:<code>:YYYY-MM-DD"
		if strings.HasPrefix(ext, "sip:") {
			if i := strings.LastIndex(ext, ":"); i > 0 {
				if sd, err := time.Parse("2006-01-02", ext[i+1:]); err == nil {
					tx.Scheduled = &sd
				}
			}
		}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], tx)
		meta[k] = [2]string{name, label}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []SIPRow{}
	today := s.Today()
	for _, k := range order {
		if len(groups[k]) < 2 { // one instalment is a purchase, not a SIP pattern
			continue
		}
		st := analysis.TrackSIP(groups[k], today)
		out = append(out, SIPRow{SchemeCode: k.code, Name: meta[k][0], AccountID: k.acc, AccountName: meta[k][1], SIPStatus: st})
	}
	return out, nil
}

// ---------- dividends ----------

type DividendResult struct {
	Rows     []analysis.DividendRow `json:"rows"`
	Received float64                `json:"received"` // last 12 months, estimated from corporate actions
	Upcoming float64                `json:"upcoming"`
	Recorded float64                `json:"recordedTxns"` // 'dividend' transactions the user entered/imported (12 months)
	From     string                 `json:"from"`
	Note     string                 `json:"note,omitempty"`
}

// Dividends: corporate_action dividends (last 12 months + announced) × shares held before each ex-date.
// Transaction-backed positions use their dated buys/sells; snapshot holdings assume today's quantity.
func (s *Store) Dividends(ctx context.Context, user uuid.UUID) (DividendResult, error) {
	today := s.Today()
	from := today.AddDate(-1, 0, 0)
	res := DividendResult{From: from.Format("2006-01-02")}
	rows, err := s.Pool.Query(ctx, `select c.instrument_id, coalesce(i.nse_symbol, ''), i.name, c.ex_date, c.amount_per_share::float8
		from corporate_action c join instrument i on i.id = c.instrument_id
		where c.kind = 'dividend' and c.amount_per_share > 0 and c.ex_date >= $2
		  and (exists (select 1 from holding h where h.user_id = $1 and h.instrument_id = c.instrument_id and h.qty > 0)
		    or exists (select 1 from portfolio_txn t where t.user_id = $1 and t.instrument_id = c.instrument_id and t.txn_date < c.ex_date))
		order by c.ex_date`, user, from)
	if err != nil {
		return res, err
	}
	acts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (analysis.DividendAction, error) {
		var a analysis.DividendAction
		err := r.Scan(&a.InstrumentID, &a.Symbol, &a.Name, &a.ExDate, &a.PerShare)
		return a, err
	})
	if err != nil {
		return res, err
	}
	// quantities
	type chg struct {
		d   time.Time
		qty float64
	}
	txq := map[int64][]chg{}
	snap := map[int64]float64{}
	r2, err := s.Pool.Query(ctx, `select instrument_id, txn_date, kind, qty::float8 from portfolio_txn
		where user_id = $1 and instrument_id is not null and kind in ('buy','sell','opening','bonus','switch_in','switch_out','sip','redeem')`, user)
	if err != nil {
		return res, err
	}
	for r2.Next() {
		var id int64
		var d time.Time
		var kind string
		var q float64
		if err := r2.Scan(&id, &d, &kind, &q); err != nil {
			r2.Close()
			return res, err
		}
		if sellKinds[kind] {
			q = -q
		}
		txq[id] = append(txq[id], chg{d, q})
	}
	r2.Close()
	r3, err := s.Pool.Query(ctx, `select h.instrument_id, sum(h.qty)::float8 from holding h where h.user_id = $1 and h.instrument_id is not null and h.qty > 0
		and not exists (select 1 from portfolio_txn t where t.account_id = h.account_id and t.instrument_id = h.instrument_id) group by 1`, user)
	if err != nil {
		return res, err
	}
	for r3.Next() {
		var id int64
		var q float64
		if err := r3.Scan(&id, &q); err != nil {
			r3.Close()
			return res, err
		}
		snap[id] = q
	}
	r3.Close()
	qtyAt := func(id int64, ex time.Time) (float64, bool) {
		q := 0.0
		for _, c := range txq[id] {
			if c.d.Before(ex) {
				q += c.qty
			}
		}
		est := false
		if sq := snap[id]; sq > 0 {
			q += sq
			est = true
		}
		return q, est
	}
	res.Rows, res.Received, res.Upcoming = analysis.DividendIncome(acts, qtyAt, today)
	if err := s.Pool.QueryRow(ctx, `select coalesce(sum(amount), 0)::float8 from portfolio_txn where user_id = $1 and kind = 'dividend' and txn_date >= $2`,
		user, from).Scan(&res.Recorded); err != nil {
		return res, err
	}
	if len(acts) == 0 {
		res.Note = "No dividend corporate actions loaded for your stocks yet (Phase 4's corporate_actions pipeline fills them)."
	}
	return res, nil
}

// ---------- targets ----------

func (s *Store) Targets(ctx context.Context, user uuid.UUID) ([]analysis.Target, error) {
	rows, err := s.Pool.Query(ctx, `select bucket, target_pct::float8 from target_allocation where user_id = $1 order by target_pct desc, bucket`, user)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (analysis.Target, error) {
		var t analysis.Target
		err := r.Scan(&t.Bucket, &t.TargetPct)
		return t, err
	})
	if out == nil {
		out = []analysis.Target{}
	}
	return out, err
}

func (s *Store) SetTargets(ctx context.Context, user uuid.UUID, ts []analysis.Target) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from target_allocation where user_id = $1`, user); err != nil {
		return err
	}
	for _, t := range ts {
		if _, err := tx.Exec(ctx, `insert into target_allocation (user_id, bucket, target_pct) values ($1, $2, $3)`, user, t.Bucket, t.TargetPct); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ActualByClass is the user's ₹ per asset class (holdings + other assets), from the Phase 2 overview.
func (s *Store) ActualByClass(ctx context.Context, user uuid.UUID) (map[string]float64, error) {
	ov, err := portfoliodb.BuildOverview(ctx, s.Q, user, s.Loc)
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for _, sl := range ov.Allocation["assetClass"] {
		out[sl.Key] += sl.Value.InexactFloat64()
	}
	return out, nil
}
