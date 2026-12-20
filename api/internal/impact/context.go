package impact

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Context is what the analyst sees besides the news text (§11.1 "gather context"). Every number
// carries its date. Stored in news_impact.context for the "why" audit trail.
type Context struct {
	Symbol         string         `json:"symbol"`
	Name           string         `json:"name"`
	Sector         string         `json:"sector,omitempty"`
	Industry       string         `json:"industry,omitempty"`
	LastClose      *float64       `json:"last_close,omitempty"`
	LastCloseDate  string         `json:"last_close_date,omitempty"`
	DayChangePct   *float64       `json:"day_change_pct,omitempty"`
	Return1W       *float64       `json:"return_1w_pct,omitempty"`
	Return1M       *float64       `json:"return_1m_pct,omitempty"`
	Return1Y       *float64       `json:"return_1y_pct,omitempty"`
	High52W        *float64       `json:"high_52w,omitempty"`
	Low52W         *float64       `json:"low_52w,omitempty"`
	LivePrice      *float64       `json:"live_price,omitempty"`
	LiveChangePct  *float64       `json:"live_change_pct,omitempty"`
	LiveAt         string         `json:"live_at,omitempty"`
	PriceAtNews    *float64       `json:"price_at_news,omitempty"`
	MoveSinceNews  *float64       `json:"move_since_news_pct,omitempty"`
	Valuation      map[string]any `json:"valuation,omitempty"`
	LastResults    []Quarter      `json:"last_results,omitempty"`
	Shareholding   map[string]any `json:"shareholding,omitempty"`
	PastSimilar    []PastEvent    `json:"past_similar_events,omitempty"`
	RecentHeadline []string       `json:"recent_headlines,omitempty"`
}

type Quarter struct {
	QuarterEnd string   `json:"quarter_end"`
	Revenue    *float64 `json:"revenue_cr,omitempty"`
	PAT        *float64 `json:"pat_cr,omitempty"`
	EPS        *float64 `json:"eps,omitempty"`
}

type PastEvent struct {
	Date          string   `json:"date"`
	Title         string   `json:"title"`
	NextDayExcess *float64 `json:"next_day_return_vs_nifty_pct,omitempty"`
}

// BuildContext gathers price trend, move since publish, valuation basics, last results, shareholding
// and past reactions to the same event type. Missing data is simply left out.
func BuildContext(ctx context.Context, pool *pgxpool.Pool, instrumentID int64, eventType string, published time.Time) (Context, error) {
	var c Context
	var sector, industry *string
	err := pool.QueryRow(ctx, `select coalesce(nse_symbol, bse_code, ''), name, sector, industry from instrument where id = $1`, instrumentID).
		Scan(&c.Symbol, &c.Name, &sector, &industry)
	if err != nil {
		return c, err
	}
	if sector != nil {
		c.Sector = *sector
	}
	if industry != nil {
		c.Industry = *industry
	}

	// EOD trend from instrument_stat (+ a 1-week return from price_daily)
	var d *time.Time
	_ = pool.QueryRow(ctx, `select close::float8, trade_date, change_pct::float8, return_1m::float8, return_1y::float8,
			high_52w::float8, low_52w::float8 from instrument_stat where instrument_id = $1`, instrumentID).
		Scan(&c.LastClose, &d, &c.DayChangePct, &c.Return1M, &c.Return1Y, &c.High52W, &c.Low52W)
	if d != nil {
		c.LastCloseDate = d.Format("2006-01-02")
	}
	_ = pool.QueryRow(ctx, `with p as (select close, trade_date from price_daily where instrument_id = $1 order by trade_date desc limit 6)
		select round(((max(close) filter (where rn = 1)) / nullif(max(close) filter (where rn = 6), 0) - 1) * 100, 2)::float8
		from (select close, row_number() over (order by trade_date desc) rn from p) x`, instrumentID).Scan(&c.Return1W)

	// live quote + price when the news came out
	var qa *time.Time
	_ = pool.QueryRow(ctx, `select ltp::float8, change_pct::float8, quoted_at from quote_latest where instrument_id = $1`, instrumentID).
		Scan(&c.LivePrice, &c.LiveChangePct, &qa)
	if qa != nil {
		c.LiveAt = qa.Format(time.RFC3339)
	}
	_ = pool.QueryRow(ctx, `select ltp::float8 from quote_intraday where instrument_id = $1 and quoted_at <= $2
		and quoted_at > $2::timestamptz - interval '30 minutes' order by quoted_at desc limit 1`, instrumentID, published).Scan(&c.PriceAtNews)
	if c.PriceAtNews == nil {
		_ = pool.QueryRow(ctx, `select close::float8 from price_daily where instrument_id = $1
			and trade_date < ($2::timestamptz at time zone 'Asia/Kolkata')::date order by trade_date desc limit 1`, instrumentID, published).Scan(&c.PriceAtNews)
	}
	now := c.LivePrice
	if now == nil || (qa != nil && qa.Before(published)) {
		now = c.LastClose
		if d != nil && d.Before(published.Add(-18*time.Hour)) {
			now = nil // no price after the news yet
		}
	}
	if now != nil && c.PriceAtNews != nil && *c.PriceAtNews > 0 {
		m := round2((*now / *c.PriceAtNews - 1) * 100)
		c.MoveSinceNews = &m
	}

	// valuation (Phase 5 table; may be empty)
	var pe, pb, pe5, spe, mcap *float64
	var vd *time.Time
	if err := pool.QueryRow(ctx, `select val_date, pe::float8, pb::float8, pe_5y_median::float8, sector_pe_median::float8, mcap_cr::float8
		from valuation_daily where instrument_id = $1 order by val_date desc limit 1`, instrumentID).Scan(&vd, &pe, &pb, &pe5, &spe, &mcap); err == nil {
		c.Valuation = map[string]any{"as_of": vd.Format("2006-01-02"), "pe": pe, "pb": pb, "pe_5y_median": pe5, "sector_pe_median": spe, "mcap_cr": mcap}
	}

	// last results
	rows, err := pool.Query(ctx, `select quarter_end, revenue::float8, pat::float8, eps::float8 from fundamental_quarterly
		where instrument_id = $1 order by quarter_end desc limit 5`, instrumentID)
	if err == nil {
		qs, _ := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Quarter, error) {
			var q Quarter
			var qe time.Time
			err := r.Scan(&qe, &q.Revenue, &q.PAT, &q.EPS)
			q.QuarterEnd = qe.Format("2006-01-02")
			return q, err
		})
		c.LastResults = qs
	}

	// shareholding
	var qe *time.Time
	var prom, pled *float64
	if err := pool.QueryRow(ctx, `select quarter_end, promoter_pct::float8, pledged_pct::float8 from shareholding
		where instrument_id = $1 order by quarter_end desc limit 1`, instrumentID).Scan(&qe, &prom, &pled); err == nil && qe != nil {
		c.Shareholding = map[string]any{"quarter_end": qe.Format("2006-01-02"), "promoter_pct": prom, "promoter_pledged_pct": pled}
	}

	// past reactions to the same event type (filings + news for this company), next-session return vs NIFTY 50
	if eventType != "" && eventType != "other" {
		rows, err := pool.Query(ctx, `
			with ev as (
			  (select published_at, subject as title from filing where instrument_id = $1 and event_type = $2 and published_at < $3
			     and category <> 'board_meeting_scheduled' order by published_at desc limit 3)
			  union all
			  (select n.published_at, n.title from news_item n join news_company nc on nc.news_id = n.id
			     where nc.instrument_id = $1 and n.event_type = $2 and n.published_at < $3 order by n.published_at desc limit 3)
			)
			select ev.published_at, ev.title,
			  round(((s1.close / nullif(s0.close,0) - 1) - (i1.close / nullif(i0.close,0) - 1)) * 100, 2)::float8
			from ev
			left join lateral (select close, trade_date from price_daily where instrument_id = $1
			   and trade_date < (ev.published_at at time zone 'Asia/Kolkata')::date order by trade_date desc limit 1) s0 on true
			left join lateral (select close, trade_date from price_daily where instrument_id = $1
			   and trade_date > s0.trade_date order by trade_date limit 1) s1 on true
			left join lateral (select close from index_value where index_code = 'NIFTY50' and trade_date = s0.trade_date) i0 on true
			left join lateral (select close from index_value where index_code = 'NIFTY50' and trade_date = s1.trade_date) i1 on true
			order by ev.published_at desc limit 3`, instrumentID, eventType, published)
		if err == nil {
			ps, _ := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PastEvent, error) {
				var p PastEvent
				var t time.Time
				err := r.Scan(&t, &p.Title, &p.NextDayExcess)
				p.Date = t.Format("2006-01-02")
				return p, err
			})
			c.PastSimilar = ps
		}
	}

	// other recent headlines on the company (last 3 days) for "sector / follow-up" context
	rows, err = pool.Query(ctx, `select n.title from news_item n join news_company nc on nc.news_id = n.id
		where nc.instrument_id = $1 and n.published_at between $2::timestamptz - interval '3 days' and $2
		order by n.published_at desc limit 5`, instrumentID, published)
	if err == nil {
		c.RecentHeadline, _ = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	return c, nil
}

func round2(f float64) float64 {
	if f < 0 {
		return float64(int64(f*100-0.5)) / 100
	}
	return float64(int64(f*100+0.5)) / 100
}
