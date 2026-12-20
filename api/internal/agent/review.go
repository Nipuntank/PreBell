package agent

// Review list (§12.1): the user's starred + held instruments with signal, buy zone, score, latest news
// impact and per-stock track record. Always scoped to one user.

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/google/uuid"
)

type NewsBrief struct {
	Title       string  `json:"title"`
	URL         *string `json:"url"`
	PublishedAt string  `json:"publishedAt"`
	Direction   *string `json:"direction"`
	Size        *string `json:"size"`
	Kind        string  `json:"kind"`
}

type StockTrack struct {
	N     int      `json:"n"`
	Avg3m *float64 `json:"avg3m"`
	Hit3m *float64 `json:"hit3m"`
}

type ReviewItem struct {
	Key          string      `json:"key"`
	InstrumentID *int64      `json:"instrumentId"`
	SchemeCode   *int32      `json:"schemeCode"`
	Symbol       *string     `json:"symbol"`
	Name         string      `json:"name"`
	Type         string      `json:"type"`
	Sector       *string     `json:"sector"`
	StarID       *int64      `json:"starId"`
	Starred      bool        `json:"starred"`
	Held         bool        `json:"held"`
	HoldingQty   *float64    `json:"holdingQty"`
	HoldingValue *float64    `json:"holdingValue"`
	Price        *float64    `json:"price"`
	PriceDate    *string     `json:"priceDate"`
	PriceSource  string      `json:"priceSource"`
	ChangePct    *float64    `json:"changePct"`
	TargetPrice  *float64    `json:"targetPrice"`
	ToTargetPct  *float64    `json:"toTargetPct"`
	Note         *string     `json:"note"`
	Signal       *SignalView `json:"signal"`
	News         *NewsBrief  `json:"news"`
	Track        *StockTrack `json:"track"`
	CreatedAt    *time.Time  `json:"createdAt,omitempty"`
}

type ReviewResponse struct {
	AsOf        string       `json:"asOf"`
	Items       []ReviewItem `json:"items"`
	TrackRecord TrackSummary `json:"trackRecord"`
}

// Review builds the review list for one user.
func Review(ctx context.Context, q Querier, userID uuid.UUID, loc *time.Location) (*ReviewResponse, error) {
	type pos struct {
		instr  *int64
		scheme *int32
	}
	items := map[string]*ReviewItem{}
	var order []string
	get := func(p pos) *ReviewItem {
		var key string
		if p.instr != nil {
			key = "i" + itoa(*p.instr)
		} else {
			key = "m" + itoa(int64(*p.scheme))
		}
		if it, ok := items[key]; ok {
			return it
		}
		it := &ReviewItem{Key: key, InstrumentID: p.instr, SchemeCode: p.scheme, PriceSource: "none"}
		items[key] = it
		order = append(order, key)
		return it
	}

	// stars
	rows, err := q.Query(ctx, `select id, instrument_id, scheme_code, target_price::float8, note, created_at from star where user_id = $1 order by created_at`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var p pos
		var tgt *float64
		var note *string
		var created time.Time
		if err := rows.Scan(&id, &p.instr, &p.scheme, &tgt, &note, &created); err != nil {
			rows.Close()
			return nil, err
		}
		it := get(p)
		it.StarID, it.Starred, it.TargetPrice, it.Note, it.CreatedAt = &id, true, rp(tgt), note, &created
	}
	rows.Close()
	// holdings (sum across accounts)
	rows, err = q.Query(ctx, `select instrument_id, scheme_code, sum(qty)::float8 from holding where user_id = $1 and qty > 0
		group by instrument_id, scheme_code`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p pos
		var qty float64
		if err := rows.Scan(&p.instr, &p.scheme, &qty); err != nil {
			rows.Close()
			return nil, err
		}
		it := get(p)
		it.Held = true
		qq := qty
		it.HoldingQty = &qq
	}
	rows.Close()

	tools := &Tools{DB: q, Loc: loc}
	var ids []int64
	for _, k := range order {
		it := items[k]
		if it.InstrumentID != nil {
			ids = append(ids, *it.InstrumentID)
			var sym *string
			var kind string
			if err := q.QueryRow(ctx, `select nse_symbol, name, kind, sector from instrument where id = $1`, *it.InstrumentID).
				Scan(&sym, &it.Name, &kind, &it.Sector); err != nil {
				return nil, err
			}
			it.Symbol, it.Type = sym, kind
			qv, err := tools.loadQuote(ctx, *it.InstrumentID)
			if err != nil {
				return nil, err
			}
			if qv.Price != nil {
				it.Price, it.ChangePct = qv.Price, qv.ChangePct
				d := qv.AsOf
				if len(d) > 10 {
					d = d[:10]
				}
				it.PriceDate = &d
				it.PriceSource = map[string]string{"live": "live", "close": "eod"}[qv.Source]
			}
		} else {
			var nav, prev *float64
			var navDate *time.Time
			if err := q.QueryRow(ctx, `select s.name, s.latest_nav::float8, s.latest_nav_date,
				(select nav::float8 from mf_nav n where n.scheme_code = s.scheme_code and n.nav_date < s.latest_nav_date order by nav_date desc limit 1)
				from mf_scheme s where s.scheme_code = $1`, *it.SchemeCode).Scan(&it.Name, &nav, &navDate, &prev); err != nil {
				return nil, err
			}
			it.Type = "mf"
			if nav != nil {
				it.Price, it.PriceDate, it.PriceSource = rp(nav), ds(navDate), "nav"
				it.ChangePct = pct(nav, prev)
			}
		}
		if it.Held && it.HoldingQty != nil && it.Price != nil {
			v := r2(*it.HoldingQty * *it.Price)
			it.HoldingValue = &v
		}
		if it.TargetPrice != nil && it.Price != nil && *it.Price != 0 {
			v := r2((*it.TargetPrice / *it.Price - 1) * 100)
			it.ToTargetPct = &v
		}
	}

	sigs, err := LatestSignals(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	news, err := latestNews(ctx, q, ids, loc)
	if err != nil {
		return nil, err
	}
	tracks, err := stockTracks(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	resp := &ReviewResponse{AsOf: time.Now().In(loc).Format("2006-01-02T15:04:05-07:00"), Items: []ReviewItem{}}
	for _, k := range order {
		it := items[k]
		if it.InstrumentID != nil {
			id := *it.InstrumentID
			if s := sigs[id]; s != nil {
				// in-zone check against the current price, not the signal-day close
				if it.Price != nil {
					s.InBuyZone = InZone(it.Price, s.BuyZoneLow, s.BuyZoneHigh)
				}
				it.Signal = s
			}
			it.News, it.Track = news[id], tracks[id]
		}
		resp.Items = append(resp.Items, *it)
	}
	sort.SliceStable(resp.Items, func(i, j int) bool {
		return signalRank(resp.Items[i].Signal) < signalRank(resp.Items[j].Signal)
	})
	if resp.TrackRecord, err = TrackRecord(ctx, q, 0); err != nil {
		return nil, err
	}
	return resp, nil
}

func signalRank(s *SignalView) int {
	if s == nil {
		return 9
	}
	switch s.Signal {
	case "buy":
		return 0
	case "accumulate":
		return 1
	case "hold":
		return 2
	case "wait":
		return 3
	case "avoid":
		return 4
	}
	return 8
}

func itoa(i int64) string { b, _ := json.Marshal(i); return string(b) }

// latestNews: newest analysed news/filing per instrument in the last 30 days (largest impact first).
func latestNews(ctx context.Context, q Querier, ids []int64, loc *time.Location) (map[int64]*NewsBrief, error) {
	out := map[int64]*NewsBrief{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
	  select distinct on (instrument_id) instrument_id, kind, title, url, published_at, direction, size from (
	    select nc.instrument_id, 'news' kind, n.title, n.url, n.published_at, ni.direction, ni.size
	    from news_company nc join news_item n on n.id = nc.news_id
	    left join news_impact ni on ni.news_id = n.id and ni.instrument_id = nc.instrument_id
	    where nc.instrument_id = any($1) and n.published_at > now() - interval '30 days'
	    union all
	    select f.instrument_id, 'filing', f.subject, f.url, f.published_at, ni.direction, ni.size
	    from filing f left join news_impact ni on ni.filing_id = f.id and ni.instrument_id = f.instrument_id
	    where f.instrument_id = any($1) and f.published_at > now() - interval '30 days'
	  ) x order by instrument_id, (size = 'large') desc nulls last, (size = 'medium') desc nulls last, published_at desc`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var nb NewsBrief
		var at time.Time
		if err := rows.Scan(&id, &nb.Kind, &nb.Title, &nb.URL, &at, &nb.Direction, &nb.Size); err != nil {
			return nil, err
		}
		nb.PublishedAt = at.In(loc).Format(time.RFC3339)
		out[id] = &nb
	}
	return out, rows.Err()
}

func stockTracks(ctx context.Context, q Querier, ids []int64) (map[int64]*StockTrack, error) {
	out := map[int64]*StockTrack{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `select instrument_id, count(ret_3m)::int, avg(ret_3m)::float8,
		(100.0 * avg(case when ret_3m is null then null when signal in ('buy','accumulate') then (ret_3m > 0)::int
			when signal in ('wait','avoid') then (ret_3m < 0)::int else (abs(ret_3m - coalesce(bench_3m,0)) < 5)::int end))::float8
		from signal_outcome where instrument_id = any($1) group by instrument_id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var t StockTrack
		if err := rows.Scan(&id, &t.N, &t.Avg3m, &t.Hit3m); err != nil {
			return nil, err
		}
		t.Avg3m, t.Hit3m = rp(t.Avg3m), rp(t.Hit3m)
		if t.N > 0 {
			tt := t
			out[id] = &tt
		}
	}
	return out, rows.Err()
}

// SignalDetail is GET /api/signals/{symbol}.
type SignalDetail struct {
	Symbol     string         `json:"symbol"`
	Name       string         `json:"name"`
	Sector     *string        `json:"sector"`
	Latest     *SignalView    `json:"latest"`
	Technicals map[string]any `json:"technicals"`
	Valuation  map[string]any `json:"valuation"`
	History    []SignalPoint  `json:"history"`
	Track      map[string]any `json:"track"`
}

// LoadSignalDetail assembles the signal card data (shared data, no user scoping needed).
func LoadSignalDetail(ctx context.Context, q Querier, in *Instrument) (*SignalDetail, error) {
	d := &SignalDetail{Symbol: in.Symbol, Name: in.Name, Sector: in.Sector}
	var err error
	if d.Latest, err = LatestSignal(ctx, q, in.ID); err != nil {
		return nil, err
	}
	if d.History, err = SignalHistory(ctx, q, in.ID, 180); err != nil {
		return nil, err
	}
	var td time.Time
	var dma50, dma200, rsi, vr, sup, res *float64
	var trend *string
	if q.QueryRow(ctx, `select trade_date, dma50::float8, dma200::float8, rsi14::float8, vol_ratio_20d::float8, support::float8, resistance::float8, trend
		from technical_daily where instrument_id = $1 order by trade_date desc limit 1`, in.ID).Scan(&td, &dma50, &dma200, &rsi, &vr, &sup, &res, &trend) == nil {
		d.Technicals = map[string]any{"date": dstr(td), "trend": trend, "dma50": rp(dma50), "dma200": rp(dma200), "rsi14": rp(rsi),
			"volRatio20d": rp(vr), "support": rp(sup), "resistance": rp(res)}
	}
	var vd time.Time
	var pe, pb, ev, pe5, spe, fl, fm, fh, price *float64
	if q.QueryRow(ctx, `select val_date, pe::float8, pb::float8, ev_ebitda::float8, pe_5y_median::float8, sector_pe_median::float8,
		fair_low::float8, fair_mid::float8, fair_high::float8, price::float8 from valuation_daily where instrument_id = $1 order by val_date desc limit 1`, in.ID).
		Scan(&vd, &pe, &pb, &ev, &pe5, &spe, &fl, &fm, &fh, &price) == nil {
		d.Valuation = map[string]any{"date": dstr(vd), "pe": rp(pe), "pb": rp(pb), "evEbitda": rp(ev), "pe5yMedian": rp(pe5),
			"sectorPeMedian": rp(spe), "fairLow": rp(fl), "fairMid": rp(fm), "fairHigh": rp(fh), "price": rp(price)}
	}
	tr, err := TrackRecord(ctx, q, in.ID)
	if err != nil {
		return nil, err
	}
	recent, err := RecentOutcomes(ctx, q, in.ID, 12)
	if err != nil {
		return nil, err
	}
	d.Track = map[string]any{"bySignal": tr.BySignal, "recent": recent, "note": TrackNote}
	return d, nil
}
