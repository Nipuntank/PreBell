package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/analysis"
)

type ScreenRow struct {
	InstrumentID int64    `json:"instrumentId"`
	Symbol       *string  `json:"symbol"`
	Name         string   `json:"name"`
	Sector       string   `json:"sector"`
	McapBucket   *string  `json:"mcapBucket"`
	Nifty500     bool     `json:"isNifty500"`
	Price        *float64 `json:"price"`
	ChangePct    *float64 `json:"changePct"`
	Return1M     *float64 `json:"return1m"`
	Return1Y     *float64 `json:"return1y"`
	High52w      *float64 `json:"high52w"`
	OffHighPct   *float64 `json:"offHighPct"`
	McapCr       *float64 `json:"mcapCr"`
	PE           *float64 `json:"pe"`
	PB           *float64 `json:"pb"`
	ROE          *float64 `json:"roe"`
	ROCE         *float64 `json:"roce"`
	DE           *float64 `json:"de"`
	Score        *float64 `json:"score"`
	Signal       *string  `json:"signal"`
}

type ScreenResult struct {
	Rows     []ScreenRow    `json:"rows"`
	Total    int            `json:"total"`
	Coverage map[string]int `json:"coverage"` // how many stocks in the universe have each metric
}

func (s *Store) Caps(ctx context.Context) analysis.ScreenCaps {
	var ok bool
	_ = s.Pool.QueryRow(ctx, `select to_regclass('public.valuation_daily') is not null`).Scan(&ok)
	return analysis.ScreenCaps{HasValuation: ok}
}

func (s *Store) RunScreen(ctx context.Context, req analysis.ScreenRequest) (ScreenResult, error) {
	res := ScreenResult{Rows: []ScreenRow{}}
	sql, args, err := analysis.BuildScreenSQL(req, s.Caps(ctx))
	if err != nil {
		return res, &BadInput{err.Error()}
	}
	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	for rows.Next() {
		var r ScreenRow
		var total int64
		if err := rows.Scan(&r.InstrumentID, &r.Symbol, &r.Name, &r.Sector, &r.McapBucket, &r.Nifty500, &r.Price, &r.ChangePct,
			&r.Return1M, &r.Return1Y, &r.High52w, &r.OffHighPct, &r.McapCr, &r.PE, &r.PB, &r.ROE, &r.ROCE, &r.DE, &r.Score, &r.Signal, &total); err != nil {
			return res, err
		}
		res.Total = int(total)
		res.Rows = append(res.Rows, r)
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	return res, nil
}

// Coverage counts how many stocks have the data each filter needs (so the UI can explain empty results).
func (s *Store) Coverage(ctx context.Context) (map[string]int, error) {
	sql, args, err := analysis.BuildScreenSQL(analysis.ScreenRequest{Universe: "all", Limit: 500}, s.Caps(ctx))
	if err != nil {
		return nil, err
	}
	// reuse the base CTE: wrap it and count non-null columns
	i := strings.Index(sql, "select instrument_id, symbol")
	base := sql[:i]
	q := base + `select count(*), count(price), count(mcap_cr), count(pe), count(pb), count(roe), count(roce), count(de),
		count(return_1y), count(off_high_pct), count(score), count(signal), count(*) filter (where is_nifty500) from base`
	_ = args
	var c [13]int
	if err := s.Pool.QueryRow(ctx, q).Scan(&c[0], &c[1], &c[2], &c[3], &c[4], &c[5], &c[6], &c[7], &c[8], &c[9], &c[10], &c[11], &c[12]); err != nil {
		return nil, err
	}
	return map[string]int{"stocks": c[0], "price": c[1], "mcap_cr": c[2], "pe": c[3], "pb": c[4], "roe": c[5], "roce": c[6], "de": c[7],
		"return_1y": c[8], "off_high_pct": c[9], "score": c[10], "signal": c[11], "nifty500": c[12]}, nil
}

// BadInput is a validation error safe to show to the user.
type BadInput struct{ Msg string }

func (e *BadInput) Error() string { return e.Msg }

// ---------- saved screens ----------

type SavedScreen struct {
	ID            int64                   `json:"id"`
	Name          string                  `json:"name"`
	Filters       []analysis.ScreenFilter `json:"filters"`
	Universe      string                  `json:"universe"`
	Sort          string                  `json:"sort"`
	AlertsEnabled bool                    `json:"alertsEnabled"`
	LastMatches   int                     `json:"lastMatches"`
	LastRunAt     *time.Time              `json:"lastRunAt"`
	CreatedAt     time.Time               `json:"createdAt"`
}

// stored shape of saved_screen.filters: {"filters": [...], "universe": "..."}
type storedFilters struct {
	Filters  []analysis.ScreenFilter `json:"filters"`
	Universe string                  `json:"universe"`
}

const savedCols = `id, name, filters, coalesce(sort, ''), alerts_enabled, cardinality(last_match_ids), last_run_at, created_at`

func scanSaved(r pgx.Row) (SavedScreen, error) {
	var sc SavedScreen
	var raw []byte
	if err := r.Scan(&sc.ID, &sc.Name, &raw, &sc.Sort, &sc.AlertsEnabled, &sc.LastMatches, &sc.LastRunAt, &sc.CreatedAt); err != nil {
		return sc, err
	}
	var st storedFilters
	if json.Unmarshal(raw, &st) != nil || st.Filters == nil {
		// tolerate a bare array
		_ = json.Unmarshal(raw, &st.Filters)
	}
	sc.Filters, sc.Universe = st.Filters, st.Universe
	if sc.Filters == nil {
		sc.Filters = []analysis.ScreenFilter{}
	}
	if sc.Universe == "" {
		sc.Universe = "nifty500"
	}
	return sc, nil
}

func (s *Store) ListScreens(ctx context.Context, user uuid.UUID) ([]SavedScreen, error) {
	rows, err := s.Pool.Query(ctx, `select `+savedCols+` from saved_screen where user_id = $1 order by name`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SavedScreen{}
	for rows.Next() {
		sc, err := scanSaved(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

func (s *Store) GetScreen(ctx context.Context, user uuid.UUID, id int64) (SavedScreen, error) {
	return scanSaved(s.Pool.QueryRow(ctx, `select `+savedCols+` from saved_screen where id = $1 and user_id = $2`, id, user))
}

var ErrDuplicateName = errors.New("a saved screen with this name already exists")

func validateSaved(in SavedScreen) (SavedScreen, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return in, &BadInput{"name must be 1–80 characters"}
	}
	if _, _, err := analysis.BuildScreenSQL(analysis.ScreenRequest{Filters: in.Filters, Universe: in.Universe, Sort: in.Sort}, analysis.ScreenCaps{}); err != nil {
		return in, &BadInput{err.Error()}
	}
	if in.Universe == "" {
		in.Universe = "nifty500"
	}
	return in, nil
}

func (s *Store) CreateScreen(ctx context.Context, user uuid.UUID, in SavedScreen) (SavedScreen, error) {
	in, err := validateSaved(in)
	if err != nil {
		return in, err
	}
	var n int
	if err := s.Pool.QueryRow(ctx, `select count(*) from saved_screen where user_id = $1`, user).Scan(&n); err != nil {
		return in, err
	}
	if n >= 50 {
		return in, &BadInput{"at most 50 saved screens"}
	}
	b, _ := json.Marshal(storedFilters{Filters: in.Filters, Universe: in.Universe})
	sc, err := scanSaved(s.Pool.QueryRow(ctx, `insert into saved_screen (user_id, name, filters, sort, alerts_enabled)
		values ($1, $2, $3, nullif($4, ''), $5) on conflict (user_id, name) do nothing returning `+savedCols,
		user, in.Name, b, in.Sort, in.AlertsEnabled))
	if errors.Is(err, pgx.ErrNoRows) {
		return sc, ErrDuplicateName
	}
	return sc, err
}

// UpdateScreen replaces name/filters/sort/alerts. Changing the filters resets the baseline so the
// next daily run does not report every current match as "new".
func (s *Store) UpdateScreen(ctx context.Context, user uuid.UUID, id int64, in SavedScreen) (SavedScreen, error) {
	in, err := validateSaved(in)
	if err != nil {
		return in, err
	}
	b, _ := json.Marshal(storedFilters{Filters: in.Filters, Universe: in.Universe})
	sc, err := scanSaved(s.Pool.QueryRow(ctx, `update saved_screen set name = $3, filters = $4, sort = nullif($5, ''), alerts_enabled = $6,
		last_match_ids = case when filters is distinct from $4 then '{}' else last_match_ids end,
		last_run_at = case when filters is distinct from $4 then null else last_run_at end
		where id = $1 and user_id = $2 returning `+savedCols, id, user, in.Name, b, in.Sort, in.AlertsEnabled))
	if err != nil && strings.Contains(err.Error(), "saved_screen_user_id_name_key") {
		return sc, ErrDuplicateName
	}
	return sc, err
}

func (s *Store) DeleteScreen(ctx context.Context, user uuid.UUID, id int64) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `delete from saved_screen where id = $1 and user_id = $2`, id, user)
	return tag.RowsAffected() == 1, err
}

// ---------- daily "new matches" ----------

type ScreenAlertStats struct {
	Screens   int `json:"screens"`
	Alerts    int `json:"alerts"`
	Baselined int `json:"baselined"`
}

// DailyScreenAlerts runs every saved screen with alerts on. The first run only records a baseline;
// later runs queue one digest alert_event per screen listing stocks that newly match.
func (s *Store) DailyScreenAlerts(ctx context.Context) (ScreenAlertStats, error) {
	var st ScreenAlertStats
	var rows pgx.Rows
	var err error
	if len(s.Only) > 0 {
		rows, err = s.Pool.Query(ctx, `select user_id, `+savedCols+`, last_match_ids from saved_screen where alerts_enabled and user_id = any($1) order by id`, s.Only)
	} else {
		rows, err = s.Pool.Query(ctx, `select user_id, `+savedCols+`, last_match_ids from saved_screen where alerts_enabled order by id`)
	}
	if err != nil {
		return st, err
	}
	type item struct {
		user uuid.UUID
		sc   SavedScreen
		prev []int64
	}
	var items []item
	for rows.Next() {
		var it item
		var raw []byte
		if err := rows.Scan(&it.user, &it.sc.ID, &it.sc.Name, &raw, &it.sc.Sort, &it.sc.AlertsEnabled, &it.sc.LastMatches, &it.sc.LastRunAt, &it.sc.CreatedAt, &it.prev); err != nil {
			rows.Close()
			return st, err
		}
		var sf storedFilters
		_ = json.Unmarshal(raw, &sf)
		it.sc.Filters, it.sc.Universe = sf.Filters, sf.Universe
		items = append(items, it)
	}
	rows.Close()
	today := s.Today().Format("2006-01-02")
	for _, it := range items {
		st.Screens++
		res, err := s.RunScreen(ctx, analysis.ScreenRequest{Filters: it.sc.Filters, Universe: it.sc.Universe, Sort: it.sc.Sort, Limit: 500})
		if err != nil {
			return st, fmt.Errorf("screen %d: %w", it.sc.ID, err)
		}
		ids := make([]int64, 0, len(res.Rows))
		names := map[int64]string{}
		for _, r := range res.Rows {
			ids = append(ids, r.InstrumentID)
			names[r.InstrumentID] = r.Name
			if r.Symbol != nil {
				names[r.InstrumentID] = *r.Symbol
			}
		}
		if it.sc.LastRunAt == nil {
			st.Baselined++
		} else if fresh := analysis.NewMatches(it.prev, ids); len(fresh) > 0 {
			lines := []string{}
			for i, id := range fresh {
				if i == 10 {
					lines = append(lines, fmt.Sprintf("…and %d more", len(fresh)-10))
					break
				}
				lines = append(lines, names[id])
			}
			title := fmt.Sprintf("Screener \"%s\": %d new match(es)", it.sc.Name, len(fresh))
			payload, _ := json.Marshal(map[string]any{"title": title, "lines": lines, "url": fmt.Sprintf("/screener?saved=%d", it.sc.ID)})
			tag, err := s.Pool.Exec(ctx, `insert into alert_event (user_id, kind, severity, dedupe_key, message, payload, status)
				values ($1, 'generic', 'digest', $2, $3, $4, 'queued') on conflict (user_id, dedupe_key) do nothing`,
				it.user, fmt.Sprintf("p6:screen:%d:%s", it.sc.ID, today), title+": "+strings.Join(lines, ", "), payload)
			if err != nil {
				return st, err
			}
			st.Alerts += int(tag.RowsAffected())
		}
		if _, err := s.Pool.Exec(ctx, `update saved_screen set last_match_ids = $2, last_run_at = now() where id = $1`, it.sc.ID, ids); err != nil {
			return st, err
		}
	}
	return st, nil
}
