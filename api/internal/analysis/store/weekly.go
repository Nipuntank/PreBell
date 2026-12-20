package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/analysis"
)

// Weekly report = brief_item rows (brief_kind 'weekly', content.producer 'p6'). Phase 3 sends the
// brief; the website reads the same rows back. Text is built by code — no AI needed.

const Producer = "p6"

type Section struct {
	Section  string         `json:"section"`
	Priority int            `json:"priority"`
	Title    string         `json:"title"`
	Text     string         `json:"text"`
	Lines    []string       `json:"lines"`
	Data     map[string]any `json:"data,omitempty"`
}

// Mover is one holding's change over the week.
type Mover struct {
	Name      string  `json:"name"`
	Symbol    string  `json:"symbol,omitempty"`
	ChangePct float64 `json:"changePct"`
	ChangeAbs float64 `json:"changeAbs"`
	Value     float64 `json:"value"`
}

// BuildWeekly assembles the sections for one user as of `asOf` (normally the Sunday).
// summarize, when non-nil, may add a short AI paragraph (Phase 5's internal/llm); errors are ignored.
func (s *Store) BuildWeekly(ctx context.Context, user uuid.UUID, asOf time.Time) ([]Section, error) {
	var out []Section
	weekAgo := asOf.AddDate(0, 0, -7)

	// 1. portfolio change (snapshots, rebuilt series as fallback)
	if err := s.EnsureHistory(ctx, user, 30, 5); err != nil {
		return nil, err
	}
	snaps, err := s.Snapshots(ctx, user, asOf.AddDate(0, 0, -21))
	if err != nil {
		return nil, err
	}
	var now, then *SnapshotRow
	for i := range snaps {
		d, _ := time.Parse("2006-01-02", snaps[i].Date)
		if !d.After(asOf) {
			now = &snaps[i]
		}
		if !d.After(weekAgo) {
			then = &snaps[i]
		}
	}
	pf := Section{Section: "portfolio", Priority: 1, Title: "Your week", Lines: []string{}}
	if now != nil {
		nv := mkt(now)
		pf.Data = map[string]any{"value": round2(nv), "asOf": now.Date}
		if then != nil {
			tv := mkt(then)
			// flows between the two dates (money added is not a gain)
			flow := 0.0
			for _, sr := range snaps {
				if sr.Date > then.Date && sr.Date <= now.Date {
					flow += sr.Flow
				}
			}
			ch := nv - tv - flow
			chPct := 0.0
			if tv > 0 {
				chPct = ch / tv * 100
			}
			pf.Text = fmt.Sprintf("Holdings ₹%s (%s, %+.2f%% this week)", inr(nv), money(ch), chPct)
			pf.Data["change"], pf.Data["changePct"], pf.Data["from"], pf.Data["netAdded"] = round2(ch), round2(chPct), then.Date, round2(flow)
			if math.Abs(flow) >= 1 {
				pf.Lines = append(pf.Lines, fmt.Sprintf("Net money added this week: ₹%s (not counted as gain)", inr(flow)))
			}
		} else {
			pf.Text = fmt.Sprintf("Holdings ₹%s (no value a week ago to compare)", inr(nv))
		}
		if bench, err := s.Benchmark(ctx, weekAgo.AddDate(0, 0, -5), asOf); err == nil && len(bench) >= 2 {
			var b0 *analysis.ValuePoint
			for i := range bench {
				if !bench[i].Date.After(weekAgo) {
					b0 = &bench[i]
				}
			}
			if b0 != nil && b0.Value > 0 {
				bp := (bench[len(bench)-1].Value/b0.Value - 1) * 100
				pf.Lines = append(pf.Lines, fmt.Sprintf("NIFTY 50 this week: %+.2f%%", bp))
				pf.Data["nifty50Pct"] = round2(bp)
			}
		}
	} else {
		pf.Text = "No portfolio value recorded yet."
	}
	out = append(out, pf)

	// 2. best / worst holdings
	movers, err := s.WeekMovers(ctx, user, weekAgo, asOf)
	if err != nil {
		return nil, err
	}
	if len(movers) > 0 {
		sec := Section{Section: "portfolio", Priority: 2, Title: "Best and worst holdings", Lines: []string{}}
		best, worst := topMovers(movers, 3)
		for _, m := range best {
			sec.Lines = append(sec.Lines, fmt.Sprintf("▲ %s %+.2f%% (%s)", label(m), m.ChangePct, money(m.ChangeAbs)))
		}
		for _, m := range worst {
			sec.Lines = append(sec.Lines, fmt.Sprintf("▼ %s %+.2f%% (%s)", label(m), m.ChangePct, money(m.ChangeAbs)))
		}
		if len(best) > 0 {
			sec.Text = fmt.Sprintf("Best: %s %+.1f%%", label(best[0]), best[0].ChangePct)
		}
		if len(worst) > 0 {
			sec.Text += fmt.Sprintf("; worst: %s %+.1f%%", label(worst[0]), worst[0].ChangePct)
		}
		sec.Text = strings.TrimPrefix(sec.Text, "; ")
		sec.Data = map[string]any{"best": best, "worst": worst}
		out = append(out, sec)
	}

	prefs, err := s.Prefs(ctx, user)
	if err != nil {
		return nil, err
	}

	// 3. allocation drift
	targets, err := s.Targets(ctx, user)
	if err != nil {
		return nil, err
	}
	actual, err := s.ActualByClass(ctx, user)
	if err != nil {
		return nil, err
	}
	rb := analysis.Rebalance(targets, actual, 0, prefs.DriftPct)
	alloc := Section{Section: "portfolio", Priority: 3, Title: "Allocation", Lines: []string{}, Data: map[string]any{"maxDrift": rb.MaxDrift}}
	if len(targets) == 0 {
		parts := []string{}
		for _, r := range rb.Rows {
			parts = append(parts, fmt.Sprintf("%s %.0f%%", r.Label, r.ActualPct))
		}
		alloc.Text = strings.Join(parts, " · ") + " (no targets set)"
	} else {
		var off []string
		for _, r := range rb.Rows {
			alloc.Lines = append(alloc.Lines, fmt.Sprintf("%s %.1f%% vs target %.0f%% (%+.1f pp)", r.Label, r.ActualPct, r.TargetPct, r.DriftPct))
			if r.OutOfBand {
				off = append(off, fmt.Sprintf("%s %s ₹%s", r.Label, r.Action, inr(r.Amount)))
			}
		}
		if len(off) > 0 {
			alloc.Text = fmt.Sprintf("Drift above %.0f pp — to rebalance: %s", prefs.DriftPct, strings.Join(off, ", "))
		} else {
			alloc.Text = fmt.Sprintf("Within %.0f pp of your targets (max drift %.1f pp)", prefs.DriftPct, rb.MaxDrift)
		}
	}
	out = append(out, alloc)

	// 4. concentration + overlap warnings
	pos, _, err := s.Positions(ctx, user)
	if err != nil {
		return nil, err
	}
	ex := analysis.LookThrough(pos)
	ov := analysis.OverlapAll(Funds(pos))
	ws := analysis.Concentration(ex, &ov, prefs)
	warn := Section{Section: "portfolio", Priority: 4, Title: "Warnings", Lines: []string{}}
	for _, w := range ws {
		if w.Severity == "info" {
			continue
		}
		warn.Lines = append(warn.Lines, w.Detail)
	}
	if len(warn.Lines) > 0 {
		warn.Text = fmt.Sprintf("%d concentration/overlap warning(s)", len(warn.Lines))
		out = append(out, warn)
	}

	// 5. upcoming corporate actions on holdings (next 14 days)
	ev, err := s.UpcomingActions(ctx, user, asOf, asOf.AddDate(0, 0, 14))
	if err != nil {
		return nil, err
	}
	if len(ev) > 0 {
		sec := Section{Section: "events", Priority: 5, Title: "Coming up (next 2 weeks)", Lines: ev, Text: fmt.Sprintf("%d corporate action(s) on your holdings", len(ev))}
		out = append(out, sec)
	}

	// 6. signal changes on holdings (Phase 5 tables; empty until signals exist)
	sig, err := s.SignalChanges(ctx, user, weekAgo, asOf)
	if err != nil {
		return nil, err
	}
	if len(sig) > 0 {
		out = append(out, Section{Section: "signals", Priority: 6, Title: "Signal changes on your holdings", Lines: sig, Text: fmt.Sprintf("%d signal change(s) this week", len(sig))})
	}
	return out, nil
}

func mkt(r *SnapshotRow) float64 {
	if r.Market != nil {
		return *r.Market
	}
	return r.Value.InexactFloat64()
}

func label(m Mover) string {
	if m.Symbol != "" {
		return m.Symbol
	}
	return m.Name
}

func topMovers(ms []Mover, n int) (best, worst []Mover) {
	s := append([]Mover(nil), ms...)
	sort.Slice(s, func(i, j int) bool { return s[i].ChangePct > s[j].ChangePct })
	for _, m := range s {
		if m.ChangePct > 0 && len(best) < n {
			best = append(best, m)
		}
	}
	for i := len(s) - 1; i >= 0 && len(worst) < n; i-- {
		if s[i].ChangePct < 0 {
			worst = append(worst, s[i])
		}
	}
	if best == nil {
		best = []Mover{}
	}
	if worst == nil {
		worst = []Mover{}
	}
	return
}

// WeekMovers: each open holding's price/NAV change between the last close on/before `from` and on/before `to`.
func (s *Store) WeekMovers(ctx context.Context, user uuid.UUID, from, to time.Time) ([]Mover, error) {
	rows, err := s.Pool.Query(ctx, `
		with h as (
		  select instrument_id, scheme_code, sum(qty)::float8 as qty from holding where user_id = $1 and qty > 0 group by 1, 2
		)
		select coalesce(i.name, m.name), coalesce(i.nse_symbol, ''), h.qty, p1.v, p0.v
		from h
		left join instrument i on i.id = h.instrument_id
		left join mf_scheme m on m.scheme_code = h.scheme_code
		left join lateral (
		  select x.v from (
		    select close::float8 as v, trade_date as d from price_daily where instrument_id = h.instrument_id and trade_date <= $3
		    union all select nav::float8, nav_date from mf_nav where scheme_code = h.scheme_code and nav_date <= $3
		  ) x order by x.d desc limit 1) p1 on true
		left join lateral (
		  select x.v from (
		    select close::float8 as v, trade_date as d from price_daily where instrument_id = h.instrument_id and trade_date <= $2
		    union all select nav::float8, nav_date from mf_nav where scheme_code = h.scheme_code and nav_date <= $2
		  ) x order by x.d desc limit 1) p0 on true`, user, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mover
	for rows.Next() {
		var m Mover
		var qty float64
		var p1, p0 *float64
		if err := rows.Scan(&m.Name, &m.Symbol, &qty, &p1, &p0); err != nil {
			return nil, err
		}
		if p1 == nil || p0 == nil || *p0 <= 0 {
			continue
		}
		m.ChangePct = round2((*p1 / *p0 - 1) * 100)
		m.ChangeAbs = round2(qty * (*p1 - *p0))
		m.Value = round2(qty * *p1)
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpcomingActions lists corporate actions with ex-date in (from, to] on stocks the user holds.
func (s *Store) UpcomingActions(ctx context.Context, user uuid.UUID, from, to time.Time) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `select coalesce(i.nse_symbol, i.name), c.kind, c.ex_date, c.amount_per_share::float8, c.ratio_from::float8, c.ratio_to::float8,
		(select sum(qty)::float8 from holding h where h.user_id = $1 and h.instrument_id = c.instrument_id)
		from corporate_action c join instrument i on i.id = c.instrument_id
		where c.ex_date > $2 and c.ex_date <= $3
		  and exists (select 1 from holding h where h.user_id = $1 and h.instrument_id = c.instrument_id and h.qty > 0)
		order by c.ex_date`, user, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var sym, kind string
		var ex time.Time
		var amt, rf, rt, qty *float64
		if err := rows.Scan(&sym, &kind, &ex, &amt, &rf, &rt, &qty); err != nil {
			return nil, err
		}
		line := fmt.Sprintf("%s %s — ex-date %s", sym, kind, ex.Format("2 Jan"))
		if kind == "dividend" && amt != nil {
			line = fmt.Sprintf("%s dividend ₹%.2f/share — ex-date %s", sym, *amt, ex.Format("2 Jan"))
			if qty != nil {
				line += fmt.Sprintf(" (≈ ₹%s for you)", inr(*amt**qty))
			}
		} else if rf != nil && rt != nil {
			line = fmt.Sprintf("%s %s %g:%g — ex-date %s", sym, kind, *rf, *rt, ex.Format("2 Jan"))
		}
		out = append(out, line)
	}
	return out, rows.Err()
}

// SignalChanges lists held/starred stocks whose signal changed in (from, to].
func (s *Store) SignalChanges(ctx context.Context, user uuid.UUID, from, to time.Time) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		with mine as (
		  select instrument_id from holding where user_id = $1 and qty > 0 and instrument_id is not null
		  union select instrument_id from star where user_id = $1 and instrument_id is not null
		), s as (
		  select g.instrument_id, g.signal_date, g.signal,
		         lag(g.signal) over (partition by g.instrument_id order by g.signal_date) as prev
		  from signal_daily g join mine on mine.instrument_id = g.instrument_id
		  where g.signal_date > $2::date - 30 and g.signal_date <= $3
		)
		select coalesce(i.nse_symbol, i.name), s.prev, s.signal, s.signal_date
		from s join instrument i on i.id = s.instrument_id
		where s.signal_date > $2 and s.prev is not null and s.prev <> s.signal
		order by s.signal_date desc limit 20`, user, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var sym, prev, cur string
		var d time.Time
		if err := rows.Scan(&sym, &prev, &cur, &d); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("%s: %s → %s (%s)", sym, strings.Title(prev), strings.Title(cur), d.Format("2 Jan"))) //nolint:staticcheck
	}
	return out, rows.Err()
}

// SaveWeekly replaces this producer's weekly rows for (user, date).
func (s *Store) SaveWeekly(ctx context.Context, user uuid.UUID, date time.Time, secs []Section) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from brief_item where user_id = $1 and brief_kind = 'weekly' and brief_date = $2 and content->>'producer' = $3`,
		user, date, Producer); err != nil {
		return err
	}
	for _, sec := range secs {
		c := map[string]any{"producer": Producer, "title": sec.Title, "text": sec.Text, "lines": sec.Lines}
		if sec.Data != nil {
			c["data"] = sec.Data
		}
		b, _ := json.Marshal(c)
		if _, err := tx.Exec(ctx, `insert into brief_item (user_id, brief_kind, brief_date, section, priority, content) values ($1, 'weekly', $2, $3, $4, $5)`,
			user, date, sec.Section, sec.Priority, b); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

type WeeklyListItem struct {
	Date     string `json:"date"`
	Sections int    `json:"sections"`
	Headline string `json:"headline"`
}

func (s *Store) ListWeekly(ctx context.Context, user uuid.UUID) ([]WeeklyListItem, error) {
	rows, err := s.Pool.Query(ctx, `select brief_date, count(*),
		coalesce(max(content->>'text') filter (where content->>'producer' = 'p6' and priority = 1), '')
		from brief_item where user_id = $1 and brief_kind = 'weekly' group by brief_date order by brief_date desc limit 104`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WeeklyListItem{}
	for rows.Next() {
		var it WeeklyListItem
		var d time.Time
		if err := rows.Scan(&d, &it.Sections, &it.Headline); err != nil {
			return nil, err
		}
		it.Date = d.Format("2006-01-02")
		out = append(out, it)
	}
	return out, rows.Err()
}

type WeeklyItem struct {
	Section  string          `json:"section"`
	Priority int             `json:"priority"`
	Shared   bool            `json:"shared"` // market-wide item (user_id null)
	Content  json.RawMessage `json:"content"`
}

// GetWeekly returns the user's weekly rows + market-wide weekly rows for one date. ok=false when the
// user has no weekly rows that day (so another user's date is a 404, not someone else's data).
func (s *Store) GetWeekly(ctx context.Context, user uuid.UUID, date time.Time) ([]WeeklyItem, bool, error) {
	var mine int
	if err := s.Pool.QueryRow(ctx, `select count(*) from brief_item where user_id = $1 and brief_kind = 'weekly' and brief_date = $2`, user, date).Scan(&mine); err != nil {
		return nil, false, err
	}
	if mine == 0 {
		return nil, false, nil
	}
	rows, err := s.Pool.Query(ctx, `select section, priority, user_id is null, content from brief_item
		where brief_kind = 'weekly' and brief_date = $2 and (user_id = $1 or user_id is null)
		order by priority, id`, user, date)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []WeeklyItem{}
	for rows.Next() {
		var it WeeklyItem
		var p int16
		if err := rows.Scan(&it.Section, &p, &it.Shared, &it.Content); err != nil {
			return nil, false, err
		}
		it.Priority = int(p)
		out = append(out, it)
	}
	return out, true, rows.Err()
}

// ---------- outbox notices (dividends, drift) ----------

type NoticeStats struct {
	Dividends int `json:"dividends"`
	Drift     int `json:"drift"`
}

// QueueNotices adds digest alert_event rows: dividends going ex within 7 days on holdings, and
// allocation drift beyond the user's band (once per ISO week).
func (s *Store) QueueNotices(ctx context.Context, user uuid.UUID) (NoticeStats, error) {
	var st NoticeStats
	today := s.Today()
	rows, err := s.Pool.Query(ctx, `select c.instrument_id, coalesce(i.nse_symbol, i.name), c.ex_date, c.amount_per_share::float8,
		(select sum(qty)::float8 from holding h where h.user_id = $1 and h.instrument_id = c.instrument_id)
		from corporate_action c join instrument i on i.id = c.instrument_id
		where c.kind = 'dividend' and c.amount_per_share > 0 and c.ex_date > $2 and c.ex_date <= $2::date + 7
		  and exists (select 1 from holding h where h.user_id = $1 and h.instrument_id = c.instrument_id and h.qty > 0)`, user, today)
	if err != nil {
		return st, err
	}
	type div struct {
		id       int64
		sym      string
		ex       time.Time
		amt, qty float64
	}
	var divs []div
	for rows.Next() {
		var d div
		var qty *float64
		if err := rows.Scan(&d.id, &d.sym, &d.ex, &d.amt, &qty); err != nil {
			rows.Close()
			return st, err
		}
		if qty != nil {
			d.qty = *qty
		}
		divs = append(divs, d)
	}
	rows.Close()
	for _, d := range divs {
		msg := fmt.Sprintf("%s goes ex-dividend on %s: ₹%.2f/share (≈ ₹%s on your %g shares)", d.sym, d.ex.Format("2 Jan"), d.amt, inr(d.amt*d.qty), d.qty)
		payload, _ := json.Marshal(map[string]any{"title": "Upcoming dividend: " + d.sym, "lines": []string{msg}, "url": "/analysis?tab=dividends"})
		tag, err := s.Pool.Exec(ctx, `insert into alert_event (user_id, kind, severity, dedupe_key, message, payload, instrument_id, status)
			values ($1, 'generic', 'digest', $2, $3, $4, $5, 'queued') on conflict (user_id, dedupe_key) do nothing`,
			user, fmt.Sprintf("p6:div:%d:%s", d.id, d.ex.Format("2006-01-02")), msg, payload, d.id)
		if err != nil {
			return st, err
		}
		st.Dividends += int(tag.RowsAffected())
	}

	targets, err := s.Targets(ctx, user)
	if err != nil || len(targets) == 0 {
		return st, err
	}
	prefs, err := s.Prefs(ctx, user)
	if err != nil {
		return st, err
	}
	actual, err := s.ActualByClass(ctx, user)
	if err != nil {
		return st, err
	}
	rb := analysis.Rebalance(targets, actual, 0, prefs.DriftPct)
	var lines []string
	for _, r := range rb.Rows {
		if r.OutOfBand {
			lines = append(lines, fmt.Sprintf("%s %.1f%% vs target %.0f%% — %s ₹%s", r.Label, r.ActualPct, r.TargetPct, r.Action, inr(r.Amount)))
		}
	}
	if len(lines) == 0 {
		return st, nil
	}
	y, w := today.ISOWeek()
	title := fmt.Sprintf("Allocation drift above %.0f pp", prefs.DriftPct)
	payload, _ := json.Marshal(map[string]any{"title": title, "lines": lines, "url": "/rebalance"})
	tag, err := s.Pool.Exec(ctx, `insert into alert_event (user_id, kind, severity, dedupe_key, message, payload, status)
		values ($1, 'generic', 'digest', $2, $3, $4, 'queued') on conflict (user_id, dedupe_key) do nothing`,
		user, fmt.Sprintf("p6:drift:%d-W%02d", y, w), title+": "+strings.Join(lines, "; "), payload)
	if err != nil {
		return st, err
	}
	st.Drift = int(tag.RowsAffected())
	return st, nil
}

// ---------- formatting ----------

func round2(x float64) float64 { return math.Round(x*100) / 100 }

// money renders a signed rupee change: +₹1,234 / −₹1,234.
func money(x float64) string {
	if x < 0 {
		return "−₹" + inr(-x)
	}
	return "+₹" + inr(x)
}

// inr formats a rupee amount the Indian way (12,34,567), no decimals.
func inr(x float64) string { return analysis.INR(x) }
