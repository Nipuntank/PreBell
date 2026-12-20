package agent

// Reading signals (written nightly by the Python `signals` job) for the API, the review list and
// the get_signal tool. The reasons jsonb shape is fixed by the Python job (see docs/agent.md).

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var signalLabels = map[string]string{"buy": "Buy", "accumulate": "Accumulate", "hold": "Hold", "wait": "Wait", "avoid": "Avoid"}

// SignalLabel returns the display label for a signal code.
func SignalLabel(s string) string {
	if l, ok := signalLabels[s]; ok {
		return l
	}
	return s
}

// HoldingLabel maps a stock signal to the holdings wording (§12.1 "Hold / Review / Consider exit").
func HoldingLabel(s string) string {
	switch s {
	case "buy", "accumulate", "hold":
		return "Hold"
	case "wait":
		return "Review"
	case "avoid":
		return "Consider exit"
	}
	return ""
}

// InZone reports whether price sits inside [low, high] (nil when any side is unknown).
func InZone(price, low, high *float64) *bool {
	if price == nil || low == nil || high == nil {
		return nil
	}
	v := *price >= *low && *price <= *high
	return &v
}

type RedFlag struct {
	Code   string `json:"code"`
	Text   string `json:"text"`
	Severe bool   `json:"severe"`
}

// Reasons mirrors signal_daily.reasons (subset the API needs; the rest is passed through as Raw).
type Reasons struct {
	Lines        []string            `json:"lines"`
	MainRisk     string              `json:"main_risk"`
	Composite    *float64            `json:"composite"`
	Factors      map[string]*float64 `json:"factors"`
	Weights      map[string]float64  `json:"weights"`
	Scores       map[string]*float64 `json:"scores"`
	RedFlags     []RedFlag           `json:"red_flags"`
	ForcedAvoid  bool                `json:"forced_avoid"`
	Technicals   map[string]any      `json:"technicals"`
	Valuation    map[string]any      `json:"valuation"`
	Returns      map[string]*float64 `json:"returns"`
	News         map[string]any      `json:"news"`
	BuyZoneBasis string              `json:"buy_zone_basis"`
	DataGaps     []string            `json:"data_gaps"`
}

// SignalView is the API/tool shape of one signal row.
type SignalView struct {
	Signal       string              `json:"signal"`
	Label        string              `json:"label"`
	HoldingLabel string              `json:"holdingLabel"`
	Date         string              `json:"date"`
	PrevSignal   *string             `json:"prevSignal"`
	Changed      bool                `json:"changed"`
	BuyZoneLow   *float64            `json:"buyZoneLow"`
	BuyZoneHigh  *float64            `json:"buyZoneHigh"`
	InBuyZone    *bool               `json:"inBuyZone"`
	Score        *float64            `json:"score"`
	Price        *float64            `json:"price"`
	Lines        []string            `json:"lines"`
	MainRisk     *string             `json:"mainRisk"`
	Explanation  *string             `json:"explanation"`
	RedFlags     []RedFlag           `json:"redFlags"`
	ForcedAvoid  bool                `json:"forcedAvoid"`
	Factors      map[string]*float64 `json:"factors"`
	Weights      map[string]float64  `json:"weights,omitempty"`
	Scores       map[string]*float64 `json:"scores"`
	DataGaps     []string            `json:"dataGaps"`
	BuyZoneBasis string              `json:"buyZoneBasis,omitempty"`
	Backfill     bool                `json:"backfill"`
	Reasons      *Reasons            `json:"-"`
}

const signalCols = `s.signal, s.signal_date, s.prev_signal, s.buy_zone_low::float8, s.buy_zone_high::float8,
	s.score_total::float8, s.price::float8, s.reasons, s.explanation, s.is_backfill`

func scanSignal(row pgx.Row) (*SignalView, error) {
	var v SignalView
	var d time.Time
	var raw []byte
	if err := row.Scan(&v.Signal, &d, &v.PrevSignal, &v.BuyZoneLow, &v.BuyZoneHigh, &v.Score, &v.Price, &raw,
		&v.Explanation, &v.Backfill); err != nil {
		return nil, err
	}
	v.Date = dstr(d)
	v.Label = SignalLabel(v.Signal)
	v.HoldingLabel = HoldingLabel(v.Signal)
	v.Changed = v.PrevSignal != nil && *v.PrevSignal != v.Signal
	v.BuyZoneLow, v.BuyZoneHigh, v.Score, v.Price = rp(v.BuyZoneLow), rp(v.BuyZoneHigh), rp(v.Score), rp(v.Price)
	var rs Reasons
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &rs)
	}
	v.Reasons = &rs
	v.Lines = nonNil(rs.Lines)
	if strings.TrimSpace(rs.MainRisk) != "" {
		m := rs.MainRisk
		v.MainRisk = &m
	}
	v.RedFlags = rs.RedFlags
	if v.RedFlags == nil {
		v.RedFlags = []RedFlag{}
	}
	v.ForcedAvoid = rs.ForcedAvoid
	v.Factors = rs.Factors
	v.Weights = rs.Weights
	v.Scores = rs.Scores
	v.DataGaps = nonNil(rs.DataGaps)
	v.BuyZoneBasis = rs.BuyZoneBasis
	if v.Score == nil && rs.Composite != nil {
		v.Score = rp(rs.Composite)
	}
	v.InBuyZone = InZone(v.Price, v.BuyZoneLow, v.BuyZoneHigh)
	return &v, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// LatestSignal returns the newest signal for an instrument (nil, nil when none).
func LatestSignal(ctx context.Context, q Querier, instrumentID int64) (*SignalView, error) {
	v, err := scanSignal(q.QueryRow(ctx, `select `+signalCols+` from signal_daily s where s.instrument_id = $1
		order by s.signal_date desc limit 1`, instrumentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

// LatestSignals returns the newest signal for each instrument id.
func LatestSignals(ctx context.Context, q Querier, ids []int64) (map[int64]*SignalView, error) {
	out := map[int64]*SignalView{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `select distinct on (s.instrument_id) s.instrument_id, `+signalCols+`
		from signal_daily s where s.instrument_id = any($1) order by s.instrument_id, s.signal_date desc`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		v, err := scanSignal(prefixRow{rows, &id})
		if err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// prefixRow scans a leading id column before the signal columns.
type prefixRow struct {
	rows pgx.Rows
	id   *int64
}

func (p prefixRow) Scan(dest ...any) error { return p.rows.Scan(append([]any{p.id}, dest...)...) }

// SignalPoint is one entry of signal history.
type SignalPoint struct {
	Date        string   `json:"date"`
	Signal      string   `json:"signal"`
	Score       *float64 `json:"score"`
	Price       *float64 `json:"price"`
	BuyZoneLow  *float64 `json:"buyZoneLow"`
	BuyZoneHigh *float64 `json:"buyZoneHigh"`
	Backfill    bool     `json:"backfill"`
}

// SignalHistory returns signals from the last `days` days, oldest first.
func SignalHistory(ctx context.Context, q Querier, instrumentID int64, days int) ([]SignalPoint, error) {
	rows, err := q.Query(ctx, `select signal_date, signal, score_total::float8, price::float8, buy_zone_low::float8,
		buy_zone_high::float8, is_backfill from signal_daily where instrument_id = $1
		and signal_date > current_date - $2::int order by signal_date`, instrumentID, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SignalPoint{}
	for rows.Next() {
		var p SignalPoint
		var d time.Time
		if err := rows.Scan(&d, &p.Signal, &p.Score, &p.Price, &p.BuyZoneLow, &p.BuyZoneHigh, &p.Backfill); err != nil {
			return nil, err
		}
		p.Date = dstr(d)
		p.Score, p.Price, p.BuyZoneLow, p.BuyZoneHigh = rp(p.Score), rp(p.Price), rp(p.BuyZoneLow), rp(p.BuyZoneHigh)
		out = append(out, p)
	}
	return out, rows.Err()
}

// TrackRow aggregates forward returns after one kind of signal.
type TrackRow struct {
	Signal   string   `json:"signal"`
	N        int      `json:"n"`
	Avg1m    *float64 `json:"avg1m"`
	Avg3m    *float64 `json:"avg3m"`
	Avg6m    *float64 `json:"avg6m"`
	Avg12m   *float64 `json:"avg12m"`
	Excess3m *float64 `json:"excess3m"` // avg (stock − Nifty 50) over 3 months
	Hit3m    *float64 `json:"hit3m"`    // % of signals whose 3m return had the "right" sign
}

type TrackSummary struct {
	BySignal []TrackRow `json:"bySignal"`
	From     *string    `json:"from"`
	To       *string    `json:"to"`
	Note     string     `json:"note"`
}

// TrackNote is shown with every track-record table.
const TrackNote = "Paper results: average return after each signal (adjusted closes, from the signal-day close). Includes back-filled point-in-time signals; past results do not predict future ones."

// TrackRecord aggregates signal_outcome, optionally for one instrument (0 = all).
// "Hit": buy/accumulate → 3m return > 0; wait/avoid → 3m return < 0; hold → |3m excess| < 5%.
func TrackRecord(ctx context.Context, q Querier, instrumentID int64) (TrackSummary, error) {
	rows, err := q.Query(ctx, `select signal, count(*)::int,
		avg(ret_1m)::float8, avg(ret_3m)::float8, avg(ret_6m)::float8, avg(ret_12m)::float8,
		avg(ret_3m - bench_3m)::float8,
		(100.0 * avg(case when ret_3m is null then null
			when signal in ('buy','accumulate') then (ret_3m > 0)::int
			when signal in ('wait','avoid') then (ret_3m < 0)::int
			else (abs(ret_3m - coalesce(bench_3m,0)) < 5)::int end))::float8,
		min(signal_date), max(signal_date)
		from signal_outcome where ($1 = 0 or instrument_id = $1)
		group by signal order by array_position(array['buy','accumulate','hold','wait','avoid'], signal)`, instrumentID)
	if err != nil {
		return TrackSummary{}, err
	}
	defer rows.Close()
	ts := TrackSummary{BySignal: []TrackRow{}, Note: TrackNote}
	var from, to *time.Time
	for rows.Next() {
		var t TrackRow
		var f, l time.Time
		if err := rows.Scan(&t.Signal, &t.N, &t.Avg1m, &t.Avg3m, &t.Avg6m, &t.Avg12m, &t.Excess3m, &t.Hit3m, &f, &l); err != nil {
			return ts, err
		}
		t.Avg1m, t.Avg3m, t.Avg6m, t.Avg12m, t.Excess3m, t.Hit3m = rp(t.Avg1m), rp(t.Avg3m), rp(t.Avg6m), rp(t.Avg12m), rp(t.Excess3m), rp(t.Hit3m)
		if from == nil || f.Before(*from) {
			ff := f
			from = &ff
		}
		if to == nil || l.After(*to) {
			ll := l
			to = &ll
		}
		ts.BySignal = append(ts.BySignal, t)
	}
	ts.From, ts.To = ds(from), ds(to)
	return ts, rows.Err()
}

// RecentOutcome is one past signal of one instrument with its paper result.
type RecentOutcome struct {
	Date   string   `json:"date"`
	Signal string   `json:"signal"`
	Entry  *float64 `json:"entry"`
	Ret1m  *float64 `json:"ret1m"`
	Ret3m  *float64 `json:"ret3m"`
	Ret6m  *float64 `json:"ret6m"`
	Ret12m *float64 `json:"ret12m"`
}

// RecentOutcomes lists signal changes (or every 4th week when unchanged) for one instrument.
func RecentOutcomes(ctx context.Context, q Querier, instrumentID int64, limit int) ([]RecentOutcome, error) {
	rows, err := q.Query(ctx, `select o.signal_date, o.signal, o.entry_close::float8, o.ret_1m::float8, o.ret_3m::float8,
		o.ret_6m::float8, o.ret_12m::float8
		from signal_outcome o join signal_daily s using (instrument_id, signal_date)
		where o.instrument_id = $1 and (s.prev_signal is null or s.prev_signal <> s.signal)
		order by o.signal_date desc limit $2`, instrumentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecentOutcome{}
	for rows.Next() {
		var r RecentOutcome
		var d time.Time
		if err := rows.Scan(&d, &r.Signal, &r.Entry, &r.Ret1m, &r.Ret3m, &r.Ret6m, &r.Ret12m); err != nil {
			return nil, err
		}
		r.Date = dstr(d)
		r.Entry, r.Ret1m, r.Ret3m, r.Ret6m, r.Ret12m = rp(r.Entry), rp(r.Ret1m), rp(r.Ret3m), rp(r.Ret6m), rp(r.Ret12m)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Instrument is a resolved stock/ETF.
type Instrument struct {
	ID     int64   `json:"id"`
	Symbol string  `json:"symbol"`
	Name   string  `json:"name"`
	Kind   string  `json:"kind"`
	Sector *string `json:"sector"`
}

// ErrUnknownSymbol: no active instrument matches.
var ErrUnknownSymbol = errors.New("unknown symbol")

// ResolveSymbol finds an instrument by NSE symbol (case-insensitive), BSE code or exact name.
func ResolveSymbol(ctx context.Context, q Querier, symbol string) (*Instrument, error) {
	s := strings.ToUpper(strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.ToUpper(symbol), ".NS"), ".BO")))
	if s == "" {
		return nil, ErrUnknownSymbol
	}
	var in Instrument
	err := q.QueryRow(ctx, `select id, coalesce(nse_symbol, bse_code, index_code, ''), name, kind, sector from instrument
		where upper(nse_symbol) = $1 or bse_code = $1 or upper(index_code) = $1 or upper(name) = $1
		order by (upper(nse_symbol) = $1) desc nulls last, is_active desc limit 1`, s).
		Scan(&in.ID, &in.Symbol, &in.Name, &in.Kind, &in.Sector)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnknownSymbol
	}
	if err != nil {
		return nil, err
	}
	return &in, nil
}
