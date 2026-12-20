// Package premarket builds the 08:40 IST pre-market outlook (Phase 7 add-on).
//
// Code first, AI second (PROJECT_SCOPE §25): every number the model sees is gathered and computed here
// — global cues, index trend, Nifty pivots / swing highs / lows, FII/DII, sector moves, overnight news +
// filings with their impact rows, today's corporate events and upcoming holidays. The model (one
// llm.ModelChat call per trading day) only picks from that data: support / resistance come back as
// level KEYS that code maps to the computed values, and "stocks to watch" are limited to symbols and
// news refs present in the pack. The per-user "your portfolio" paragraph is code-only (no AI cost).
package premarket

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/db"
	"prebell/api/internal/news"
)

// TradingDays answers "is this date an NSE trading day" (market.Calendar satisfies it).
type TradingDays interface {
	IsTradingDay(ctx context.Context, t time.Time) (bool, error)
}

// Pack is the data the model sees (also stored in market_outlook.data_pack).
type Pack struct {
	TradeDate   string       `json:"trade_date"` // the session being previewed (IST)
	GeneratedAt string       `json:"generated_at_ist"`
	Global      []GlobalCue  `json:"global_cues"`
	Indices     []IndexTrend `json:"indices"`
	NiftyLevels []Level      `json:"nifty_levels"` // computed in code; the model picks keys from here
	FiiDii      []Flow       `json:"fii_dii_cr,omitempty"`
	Sectors     *SectorMoves `json:"sector_moves,omitempty"`
	News        []NewsRef    `json:"overnight_news"`
	Events      []Event      `json:"todays_events"`
	Holidays    []Holiday    `json:"upcoming_holidays"`
	Notes       []string     `json:"data_notes,omitempty"` // e.g. "global cues are 3 days old"
}

type GlobalCue struct {
	Symbol    string   `json:"symbol"`
	Label     string   `json:"label"`
	Close     float64  `json:"close"`
	ChangePct *float64 `json:"change_pct,omitempty"`
	Date      string   `json:"date"`
}

// Bar is one daily index bar (oldest first in slices). High/Low may be 0 when the source only has closes.
type Bar struct {
	Date  time.Time
	High  float64
	Low   float64
	Close float64
}

type IndexTrend struct {
	Code      string   `json:"code"`
	Name      string   `json:"name"`
	LastClose float64  `json:"last_close"`
	LastDate  string   `json:"last_date"`
	Change1D  *float64 `json:"change_1d_pct,omitempty"`
	Return5D  *float64 `json:"return_5d_pct,omitempty"`
	Return20D *float64 `json:"return_20d_pct,omitempty"`
	SMA20     *float64 `json:"sma20,omitempty"`
	Trend     string   `json:"trend"` // up | down | sideways (close vs 20-day average + 5-day return)
}

// Level is a computed Nifty level the model may cite by Key.
type Level struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

type Flow struct {
	Date   string   `json:"date"`
	FIINet *float64 `json:"fii_net,omitempty"`
	DIINet *float64 `json:"dii_net,omitempty"`
}

type SectorMoves struct {
	Date  string       `json:"date"`
	Best  []SectorMove `json:"best"`
	Worst []SectorMove `json:"worst"`
}

type SectorMove struct {
	Sector       string  `json:"sector"`
	AvgChangePct float64 `json:"avg_change_pct"`
	Advances     int     `json:"advances"`
	Declines     int     `json:"declines"`
}

// NewsRef is one overnight news item / filing. Ref ("news:123" | "filing:45") is what "stocks to
// watch" may link to.
type NewsRef struct {
	Ref         string     `json:"ref"`
	Title       string     `json:"title"`
	Source      string     `json:"source"`
	PublishedAt string     `json:"published_at_ist"`
	EventType   string     `json:"event_type,omitempty"`
	Importance  int        `json:"importance"`
	Symbols     []string   `json:"symbols,omitempty"`
	Sectors     []string   `json:"sectors,omitempty"`
	Impact      *ImpactRef `json:"impact,omitempty"`
	URL         string     `json:"-"`
}

type ImpactRef struct {
	Symbol     string `json:"symbol"`
	Direction  string `json:"direction"`
	Size       string `json:"size"`
	Confidence string `json:"confidence"`
	Summary    string `json:"summary,omitempty"`
}

type Event struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
	Kind   string `json:"kind"` // results_board_meeting | ex_date
	Text   string `json:"text"`
}

type Holiday struct {
	Date        string `json:"date"`
	Description string `json:"description"`
}

// ---------- pure computations (unit-tested) ----------

func r2(f float64) float64 { return math.Round(f*100) / 100 }

func ptr(f float64) *float64 { return &f }

func hl(b Bar) (float64, float64) {
	h, l := b.High, b.Low
	if h <= 0 {
		h = b.Close
	}
	if l <= 0 {
		l = b.Close
	}
	return h, l
}

// ComputeLevels derives the levels the model may cite from daily bars (oldest first): classic floor
// pivots from the last session (P, R1, R2, S1, S2), the last session's high/low, and the 5- and
// 20-session swing highs/lows. Sorted by value. Empty when there are no bars.
func ComputeLevels(bars []Bar) []Level {
	if len(bars) == 0 {
		return nil
	}
	last := bars[len(bars)-1]
	h, l := hl(last)
	c := last.Close
	p := (h + l + c) / 3
	out := []Level{
		{"pivot", "Pivot (prev H+L+C)/3", r2(p)},
		{"r1", "R1 pivot", r2(2*p - l)},
		{"s1", "S1 pivot", r2(2*p - h)},
		{"r2", "R2 pivot", r2(p + (h - l))},
		{"s2", "S2 pivot", r2(p - (h - l))},
		{"prev_high", "Previous session high", r2(h)},
		{"prev_low", "Previous session low", r2(l)},
	}
	swing := func(n int, key, label string) {
		if len(bars) < n {
			n = len(bars)
		}
		hi, lo := 0.0, math.MaxFloat64
		for _, b := range bars[len(bars)-n:] {
			bh, bl := hl(b)
			hi = math.Max(hi, bh)
			lo = math.Min(lo, bl)
		}
		out = append(out, Level{"high_" + key, fmt.Sprintf("%s high", label), r2(hi)}, Level{"low_" + key, fmt.Sprintf("%s low", label), r2(lo)})
	}
	if len(bars) >= 3 {
		swing(5, "5d", "5-session")
	}
	if len(bars) >= 10 {
		swing(20, "20d", "20-session")
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Value < out[j].Value })
	return out
}

// Trend summarises one index from its daily bars (oldest first).
func Trend(code, name string, bars []Bar) IndexTrend {
	t := IndexTrend{Code: code, Name: name, Trend: "sideways"}
	if len(bars) == 0 {
		return t
	}
	last := bars[len(bars)-1]
	t.LastClose, t.LastDate = r2(last.Close), last.Date.Format("2006-01-02")
	ret := func(n int) *float64 {
		if len(bars) <= n || bars[len(bars)-1-n].Close <= 0 {
			return nil
		}
		return ptr(r2((last.Close/bars[len(bars)-1-n].Close - 1) * 100))
	}
	t.Change1D, t.Return5D, t.Return20D = ret(1), ret(5), ret(20)
	if len(bars) >= 20 {
		s := 0.0
		for _, b := range bars[len(bars)-20:] {
			s += b.Close
		}
		t.SMA20 = ptr(r2(s / 20))
	}
	if t.SMA20 != nil && t.Return5D != nil {
		switch {
		case last.Close > *t.SMA20 && *t.Return5D > 0.5:
			t.Trend = "up"
		case last.Close < *t.SMA20 && *t.Return5D < -0.5:
			t.Trend = "down"
		}
	}
	return t
}

var globalLabels = []struct{ Sym, Label string }{
	{"GIFTNIFTY", "GIFT Nifty"}, {"^DJI", "Dow"}, {"^IXIC", "Nasdaq"}, {"CL=F", "Crude"}, {"INR=X", "USD/INR"}, {"^TNX", "US 10Y"},
}

// GlobalCues orders and labels the GlobalLatest rows the morning brief uses.
func GlobalCues(rows []db.GlobalQuote) []GlobalCue {
	by := map[string]db.GlobalQuote{}
	for _, r := range rows {
		by[r.Symbol] = r
	}
	var out []GlobalCue
	for _, g := range globalLabels {
		r, ok := by[g.Sym]
		if !ok {
			continue
		}
		c, _ := r.Close.Float64()
		gc := GlobalCue{Symbol: g.Sym, Label: g.Label, Close: r2(c), Date: r.QuoteDate.Time.Format("2006-01-02")}
		if r.ChangePct.Valid {
			f, _ := r.ChangePct.Decimal.Float64()
			gc.ChangePct = ptr(r2(f))
		}
		out = append(out, gc)
	}
	return out
}

// ---------- DB gathering ----------

// Builder gathers the pack from the database.
type Builder struct {
	Pool *pgxpool.Pool
	Q    *db.Queries
	Cal  TradingDays
	Loc  *time.Location
}

var indexNames = map[string]string{"NIFTY50": "Nifty 50", "SENSEX": "Sensex", "BANKNIFTY": "Bank Nifty"}

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}

// PrevSessionClose is 15:30 IST on the last trading day before day (the "overnight" window start).
func PrevSessionClose(ctx context.Context, cal TradingDays, day time.Time, loc *time.Location) (time.Time, error) {
	d := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	for i := 0; i < 15; i++ {
		d = d.AddDate(0, 0, -1)
		ok, err := cal.IsTradingDay(ctx, d)
		if err != nil {
			return time.Time{}, err
		}
		if ok {
			return time.Date(d.Year(), d.Month(), d.Day(), 15, 30, 0, 0, loc), nil
		}
	}
	return d, nil
}

// Build gathers everything for the session on now's date.
func (b *Builder) Build(ctx context.Context, now time.Time) (*Pack, error) {
	now = now.In(b.Loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, b.Loc)
	p := &Pack{TradeDate: day.Format("2006-01-02"), GeneratedAt: now.Format("2006-01-02 15:04")}

	g, err := b.Q.GlobalLatest(ctx)
	if err != nil {
		return nil, err
	}
	p.Global = GlobalCues(g)
	for _, c := range p.Global {
		if d, err := time.ParseInLocation("2006-01-02", c.Date, b.Loc); err == nil && day.Sub(d) > 4*24*time.Hour {
			p.Notes = append(p.Notes, fmt.Sprintf("%s quote is from %s (stale)", c.Label, c.Date))
		}
	}

	for _, code := range []string{"NIFTY50", "SENSEX", "BANKNIFTY"} {
		bars, err := b.bars(ctx, code, day)
		if err != nil {
			return nil, err
		}
		if len(bars) == 0 {
			continue
		}
		p.Indices = append(p.Indices, Trend(code, indexNames[code], bars))
		if code == "NIFTY50" {
			p.NiftyLevels = ComputeLevels(bars)
		}
	}

	flows, err := b.Q.FiiDiiRecent(ctx, 5)
	if err != nil {
		return nil, err
	}
	for i := len(flows) - 1; i >= 0; i-- {
		f := flows[i]
		fl := Flow{Date: f.TradeDate.Time.Format("2006-01-02")}
		if f.FiiNet.Valid {
			v, _ := f.FiiNet.Decimal.Float64()
			fl.FIINet = ptr(r2(v))
		}
		if f.DiiNet.Valid {
			v, _ := f.DiiNet.Decimal.Float64()
			fl.DIINet = ptr(r2(v))
		}
		p.FiiDii = append(p.FiiDii, fl)
	}

	if sd, err := b.Q.LatestStatDate(ctx); err != nil {
		return nil, err
	} else if sd.Valid {
		rows, err := b.Q.SectorHeatmap(ctx, sd)
		if err != nil {
			return nil, err
		}
		p.Sectors = SectorSummary(sd.Time.Format("2006-01-02"), rows, 4)
	}

	since, err := PrevSessionClose(ctx, b.Cal, day, b.Loc)
	if err != nil {
		return nil, err
	}
	if p.News, err = b.news(ctx, since, now); err != nil {
		return nil, err
	}
	if p.Events, err = b.events(ctx, day); err != nil {
		return nil, err
	}
	hs, err := b.Q.HolidaysBetween(ctx, db.HolidaysBetweenParams{FromDate: pgDate(day), ToDate: pgDate(day.AddDate(0, 0, 21))})
	if err != nil {
		return nil, err
	}
	for _, h := range hs {
		if !h.IsSpecialSession {
			p.Holidays = append(p.Holidays, Holiday{Date: h.HolidayDate.Time.Format("2006-01-02"), Description: h.Description})
		}
	}
	return p, nil
}

// SectorSummary keeps the n best and n worst sectors of the last session.
func SectorSummary(date string, rows []db.SectorHeatmapRow, n int) *SectorMoves {
	if len(rows) == 0 {
		return nil
	}
	conv := func(r db.SectorHeatmapRow) SectorMove {
		f, _ := r.AvgChangePct.Float64()
		return SectorMove{Sector: r.Sector, AvgChangePct: r2(f), Advances: int(r.Advances), Declines: int(r.Declines)}
	}
	sm := &SectorMoves{Date: date}
	sorted := append([]db.SectorHeatmapRow(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].AvgChangePct.GreaterThan(sorted[j].AvgChangePct) })
	for i := 0; i < n && i < len(sorted); i++ {
		sm.Best = append(sm.Best, conv(sorted[i]))
	}
	for i := len(sorted) - 1; i >= 0 && len(sm.Worst) < n && i >= n; i-- {
		sm.Worst = append(sm.Worst, conv(sorted[i]))
	}
	return sm
}

func (b *Builder) bars(ctx context.Context, code string, before time.Time) ([]Bar, error) {
	rows, err := b.Pool.Query(ctx, `select trade_date, coalesce(high,0)::float8, coalesce(low,0)::float8, close::float8 from (
		select * from index_value where index_code = $1 and trade_date < $2::date order by trade_date desc limit 30) t
		order by trade_date`, code, before.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Bar, error) {
		var x Bar
		err := r.Scan(&x.Date, &x.High, &x.Low, &x.Close)
		return x, err
	})
}

// news: overnight items market-wide. Company items with an impact row or rule importance ≥ 3 (liquid
// names first), plus the latest market headlines with no company match (macro drivers).
func (b *Builder) news(ctx context.Context, since, until time.Time) ([]NewsRef, error) {
	rows, err := b.Pool.Query(ctx, `
		with items as (
		  select 'news'::text as kind, n.id, n.title, coalesce(n.publisher, n.source) as source, n.published_at,
		         coalesce(n.event_type, 'other') as ev, coalesce(n.importance, 1)::int as imp, n.url
		  from news_item n where n.published_at >= $1 and n.published_at <= $2
		  union all
		  select 'filing', f.id, f.subject, f.exchange || ' filing', f.published_at, coalesce(f.event_type, 'other'),
		         coalesce(f.importance, 1)::int, coalesce(f.url, '')
		  from filing f where f.published_at >= $1 and f.published_at <= $2 and f.instrument_id is not null
		), enriched as (
		  select it.*,
		    coalesce((select array_agg(x.sym order by x.n500 desc) from (
		        select distinct coalesce(i.nse_symbol, i.bse_code) as sym, i.is_nifty500 as n500
		        from instrument i where i.kind in ('stock','etf') and i.id in (
		          select nc.instrument_id from news_company nc where it.kind = 'news' and nc.news_id = it.id
		          union all select f.instrument_id from filing f where it.kind = 'filing' and f.id = it.id)) x), '{}') as syms,
		    coalesce((select array_agg(distinct i.sector) from instrument i where i.sector is not null and i.id in (
		          select nc.instrument_id from news_company nc where it.kind = 'news' and nc.news_id = it.id
		          union all select f.instrument_id from filing f where it.kind = 'filing' and f.id = it.id)), '{}') as sectors,
		    (select array[coalesce(i.nse_symbol, i.bse_code), ni.direction, ni.size, ni.confidence, coalesce(ni.summary, '')]
		       from news_impact ni join instrument i on i.id = ni.instrument_id
		       where (it.kind = 'news' and ni.news_id = it.id) or (it.kind = 'filing' and ni.filing_id = it.id)
		       order by case ni.size when 'large' then 0 when 'medium' then 1 else 2 end limit 1) as impact,
		    exists (select 1 from instrument i where i.is_nifty500 and i.id in (
		          select nc.instrument_id from news_company nc where it.kind = 'news' and nc.news_id = it.id
		          union all select f.instrument_id from filing f where it.kind = 'filing' and f.id = it.id)) as liquid
		  from items it
		), company as (
		  select * from enriched where cardinality(syms) > 0 and ev not in ('agm', 'board_meeting', 'other', 'dividend')
		    and (impact is not null or imp >= 3)
		  order by (impact is not null) desc, imp desc, liquid desc, published_at desc limit 22
		), market as (
		  select * from enriched where kind = 'news' and cardinality(syms) = 0 order by imp desc, published_at desc limit 10
		)
		select kind, id, title, source, published_at, ev, imp, url, syms, sectors, impact from company
		union all select kind, id, title, source, published_at, ev, imp, url, syms, sectors, impact from market`, since, until)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (NewsRef, error) {
		var x NewsRef
		var kind string
		var id int64
		var pub time.Time
		var impact []string
		err := r.Scan(&kind, &id, &x.Title, &x.Source, &pub, &x.EventType, &x.Importance, &x.URL, &x.Symbols, &x.Sectors, &impact)
		x.Ref = fmt.Sprintf("%s:%d", kind, id)
		x.PublishedAt = pub.In(b.Loc).Format("2006-01-02 15:04")
		x.Title = clip(x.Title, 220)
		if x.EventType == news.EvOther {
			x.EventType = ""
		}
		if len(impact) == 5 {
			x.Impact = &ImpactRef{Symbol: impact[0], Direction: impact[1], Size: impact[2], Confidence: impact[3], Summary: clip(impact[4], 240)}
		}
		return x, err
	})
}

// events: board meetings (results) and ex-dates today, Nifty 500 first.
func (b *Builder) events(ctx context.Context, day time.Time) ([]Event, error) {
	rows, err := b.Pool.Query(ctx, `
		select sym, name, kind, text from (
		  select coalesce(i.nse_symbol, i.bse_code) as sym, i.name, 'results_board_meeting' as kind,
		         'Board meeting today: ' || left(e.subject, 140) as text, i.is_nifty500 as n500
		  from upcoming_corporate_event e join instrument i on i.id = e.instrument_id
		  where e.event_date = $1::date
		  union all
		  select coalesce(i.nse_symbol, i.bse_code), i.name, 'ex_date', 'Ex-date today: ' || coalesce(c.description, c.kind), i.is_nifty500
		  from corporate_action c join instrument i on i.id = c.instrument_id where c.ex_date = $1::date
		) x where sym is not null order by n500 desc, sym limit 25`, day.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	evs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		var e Event
		err := r.Scan(&e.Symbol, &e.Name, &e.Kind, &e.Text)
		return e, err
	})
	// the same company may have filed its board meeting on both exchanges
	seen := map[string]bool{}
	out := evs[:0]
	for _, e := range evs {
		k := e.Symbol + "|" + e.Kind
		if !seen[k] {
			seen[k] = true
			out = append(out, e)
		}
	}
	return out, err
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
