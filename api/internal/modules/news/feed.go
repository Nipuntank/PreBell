package news

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
	"prebell/api/internal/impact"
	"prebell/api/internal/llm"
	"prebell/api/internal/news"
)

type company struct {
	InstrumentID int64  `json:"instrumentId"`
	Symbol       string `json:"symbol"`
	Name         string `json:"name"`
	Held         bool   `json:"held"`
	Starred      bool   `json:"starred"`
}

type impactChip struct {
	ID           int64  `json:"id"`
	InstrumentID int64  `json:"instrumentId"`
	Symbol       string `json:"symbol"`
	Direction    string `json:"direction"`
	Size         string `json:"size"`
	Horizon      string `json:"horizon"`
	Confidence   string `json:"confidence"`
	// PreBell's confidence score 0–100 (impact.ConfidenceScore, news_impact.context.score); nil until scored.
	Score *int `json:"score,omitempty"`
	// "Why it matters": the AI analysis text, so cards can expand it without another request.
	Summary         *string         `json:"summary,omitempty"`
	Why             json.RawMessage `json:"why,omitempty"`
	AlreadyPricedIn *string         `json:"alreadyPricedIn,omitempty"`
	WatchNext       *string         `json:"watchNext,omitempty"`
	// This user's rule-based What to do / Good time to buy (impact.Advise) — only for stocks they hold or starred.
	Advice *impact.Advice `json:"advice,omitempty"`
}

// itemKey: a feed item (news | filing, id).
type itemKey struct {
	kind string
	id   int64
}

type feedItem struct {
	Kind        string       `json:"kind"` // news | filing
	ID          int64        `json:"id"`
	Title       string       `json:"title"`
	URL         *string      `json:"url"`
	Source      string       `json:"source"`
	Publisher   *string      `json:"publisher"`
	PublishedAt time.Time    `json:"publishedAt"`
	Summary     *string      `json:"summary"`
	EventType   *string      `json:"eventType"`
	EventLabel  string       `json:"eventLabel"`
	Importance  *int16       `json:"importance"`
	Sentiment   *string      `json:"sentiment"`
	Category    *string      `json:"category,omitempty"`
	Companies   []company    `json:"companies"`
	Impacts     []impactChip `json:"impacts"`
	// Gist: 2–3 line plain-text summary for the card (see gistOf). GistSource: ai | feed | filing.
	Gist       *string `json:"gist"`
	GistSource string  `json:"gistSource,omitempty"`
	instrument *int64
	detail     *string // news_item.description (feed text) or filing.body
}

func fail(w http.ResponseWriter, err error) {
	slog.Error("phase4 api", "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "db error")
}

func limitParam(r *http.Request, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return def
	}
	return min(n, max)
}

// feedCursor is a keyset position in the feed: (published_at, kind, id), matching the feed's sort order
// (published_at desc, kind asc, id desc). Wire format "RFC3339Nano|kind|id"; a bare timestamp (old clients)
// means "strictly before that time".
type feedCursor struct {
	At   time.Time
	Kind string // "" = no tie-break
	ID   int64
}

func (c feedCursor) String() string {
	return c.At.Format(time.RFC3339Nano) + "|" + c.Kind + "|" + strconv.FormatInt(c.ID, 10)
}

func parseCursor(b string) (feedCursor, bool) {
	parts := strings.Split(b, "|")
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return feedCursor{}, false
	}
	if len(parts) == 3 && (parts[1] == "news" || parts[1] == "filing") {
		if id, err := strconv.ParseInt(parts[2], 10, 64); err == nil {
			return feedCursor{At: t, Kind: parts[1], ID: id}, true
		}
	}
	return feedCursor{At: t}, true
}

func beforeParam(r *http.Request) feedCursor {
	if c, ok := parseCursor(r.URL.Query().Get("before")); ok {
		return c
	}
	return feedCursor{At: time.Now().Add(24 * time.Hour)}
}

// feedQuery: one keyset page over news_item ∪ filing. scope: all | holdings | starred | mine (held or
// starred); kinds: news, filing or both; instrument optional.
func (s *handlers) feedQuery(ctx context.Context, uid uuid.UUID, scope string, wantNews, wantFilings bool, instrument *int64, before feedCursor, limit int) ([]feedItem, error) {
	rows, err := s.Pool.Query(ctx, `
		with my as (
		  select instrument_id from holding where user_id = $1 and qty > 0 and instrument_id is not null and $2 in ('holdings','mine')
		  union select instrument_id from star where user_id = $1 and instrument_id is not null and $2 in ('starred','mine')
		)
		select * from (
		  select 'news' as kind, n.id, n.title, n.url, n.source, n.publisher, n.published_at, n.summary, n.event_type,
		         n.importance, n.sentiment, null::text as category, null::bigint as instrument_id, n.description as detail
		  from news_item n
		  where $3 and n.published_at <= $6
		    and ($2 = 'all' or exists (select 1 from news_company nc where nc.news_id = n.id and nc.instrument_id in (select instrument_id from my)))
		    and ($5::bigint is null or exists (select 1 from news_company nc where nc.news_id = n.id and nc.instrument_id = $5))
		  union all
		  select 'filing', f.id, f.subject, f.url, f.exchange, null, f.published_at, f.summary, f.event_type,
		         f.importance, null, f.category, f.instrument_id, f.body
		  from filing f
		  where $4 and f.published_at <= $6 and f.category <> 'board_meeting_scheduled'
		    and ($2 = 'all' or f.instrument_id in (select instrument_id from my))
		    and ($5::bigint is null or f.instrument_id = $5)
		) x
		where published_at < $6
		   or ($8::text <> '' and published_at = $6 and (kind > $8::text or (kind = $8::text and id < $9)))
		order by published_at desc, kind, id desc
		limit $7`, uid, scope, wantNews, wantFilings, instrument, before.At, limit+1, before.Kind, before.ID)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (feedItem, error) {
		var it feedItem
		err := r.Scan(&it.Kind, &it.ID, &it.Title, &it.URL, &it.Source, &it.Publisher, &it.PublishedAt, &it.Summary,
			&it.EventType, &it.Importance, &it.Sentiment, &it.Category, &it.instrument, &it.detail)
		if it.EventType != nil {
			it.EventLabel = news.Events[*it.EventType].Label
		}
		it.Companies, it.Impacts = []company{}, []impactChip{}
		return it, err
	})
	if err != nil {
		return nil, err
	}
	return items, s.decorate(ctx, uid, items)
}

// decorate adds companies (with held/starred flags for this user) and impact chips.
func (s *handlers) decorate(ctx context.Context, uid uuid.UUID, items []feedItem) error {
	if len(items) == 0 {
		return nil
	}
	var newsIDs, filingIDs []int64
	for _, it := range items {
		if it.Kind == "news" {
			newsIDs = append(newsIDs, it.ID)
		} else {
			filingIDs = append(filingIDs, it.ID)
		}
	}
	rows, err := s.Pool.Query(ctx, `
		with h as (select distinct instrument_id from holding where user_id = $1 and qty > 0 and instrument_id is not null),
		     st as (select instrument_id from star where user_id = $1 and instrument_id is not null),
		     links as (
		       select 'news' as kind, nc.news_id as item_id, nc.instrument_id from news_company nc where nc.news_id = any($2)
		       union all
		       select 'filing', f.id, f.instrument_id from filing f where f.id = any($3) and f.instrument_id is not null)
		select l.kind, l.item_id, i.id, coalesce(i.nse_symbol, i.bse_code, ''), i.name,
		       exists(select 1 from h where h.instrument_id = i.id), exists(select 1 from st where st.instrument_id = i.id)
		from links l join instrument i on i.id = l.instrument_id order by i.name`, uid, newsIDs, filingIDs)
	if err != nil {
		return err
	}
	type key = itemKey
	comps := map[key][]company{}
	for rows.Next() {
		var k key
		var c company
		if err := rows.Scan(&k.kind, &k.id, &c.InstrumentID, &c.Symbol, &c.Name, &c.Held, &c.Starred); err != nil {
			rows.Close()
			return err
		}
		comps[k] = append(comps[k], c)
	}
	rows.Close()
	rows, err = s.Pool.Query(ctx, `select ni.id, case when ni.news_id is not null then 'news' else 'filing' end,
			coalesce(ni.news_id, ni.filing_id), ni.instrument_id, coalesce(i.nse_symbol, i.bse_code, ''),
			ni.direction, ni.size, ni.horizon, ni.confidence, ni.summary, ni.why, ni.already_priced_in, ni.watch_next,
			(ni.context -> 'score' ->> 'value')::int
		from news_impact ni join instrument i on i.id = ni.instrument_id
		where ni.news_id = any($1) or ni.filing_id = any($2)`, newsIDs, filingIDs)
	if err != nil {
		return err
	}
	imps := map[key][]impactChip{}
	for rows.Next() {
		var k key
		var c impactChip
		var why []byte
		if err := rows.Scan(&c.ID, &k.kind, &k.id, &c.InstrumentID, &c.Symbol, &c.Direction, &c.Size, &c.Horizon, &c.Confidence,
			&c.Summary, &why, &c.AlreadyPricedIn, &c.WatchNext, &c.Score); err != nil {
			rows.Close()
			return err
		}
		if len(why) > 0 {
			c.Why = json.RawMessage(why)
		}
		imps[k] = append(imps[k], c)
	}
	rows.Close()
	s.advise(ctx, uid, comps, imps)
	for i := range items {
		k := key{items[i].Kind, items[i].ID}
		if c := comps[k]; c != nil {
			items[i].Companies = c
		}
		if c := imps[k]; c != nil {
			items[i].Impacts = c
		}
		items[i].Gist, items[i].GistSource = gistOf(&items[i])
	}
	return nil
}

// advise adds the user's What to do / Good time to buy to impact chips of stocks they hold or starred
// (the same rule as the Telegram card; stock data and positions as of now). Best effort: on error the
// chips go out without advice.
func (s *handlers) advise(ctx context.Context, uid uuid.UUID, comps map[itemKey][]company, imps map[itemKey][]impactChip) {
	rel := map[int64]string{}
	for _, cs := range comps {
		for _, c := range cs {
			switch {
			case c.Held:
				rel[c.InstrumentID] = impact.RelHeld
			case c.Starred && rel[c.InstrumentID] == "":
				rel[c.InstrumentID] = impact.RelStarred
			}
		}
	}
	var ids []int64
	anyHeld := false
	for _, cs := range imps {
		for _, c := range cs {
			if r := rel[c.InstrumentID]; r != "" {
				ids = append(ids, c.InstrumentID)
				anyHeld = anyHeld || r == impact.RelHeld
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	snaps, err := impact.LoadSnapshots(ctx, s.Pool, ids)
	if err != nil {
		slog.Warn("news advice: snapshots", "err", err)
		return
	}
	positions := map[int64]impact.Position{}
	if anyHeld {
		if positions, err = impact.LoadPositions(ctx, s.Pool, uid, s.Cfg.Location); err != nil {
			slog.Warn("news advice: positions", "err", err)
			return
		}
	}
	for k, cs := range imps {
		for i, c := range cs {
			r := rel[c.InstrumentID]
			if r == "" {
				continue
			}
			in := impact.AdviceInputs{Symbol: c.Symbol, Direction: c.Direction, Size: c.Size, AIConfidence: c.Confidence,
				Relation: r, Stock: snaps[c.InstrumentID], Position: positions[c.InstrumentID]}
			if c.Score != nil {
				in.Score = *c.Score
			}
			if c.WatchNext != nil {
				in.Watch = *c.WatchNext
			}
			a := impact.Advise(in)
			imps[k][i].Advice = &a
		}
	}
}

// pageOf trims the extra row fetched by feedQuery (limit+1) and sets nextCursor only when more rows exist.
func pageOf(items []feedItem, limit int) map[string]any {
	var next *string
	if limit > 0 && len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		c := feedCursor{At: last.PublishedAt, Kind: last.Kind, ID: last.ID}.String()
		next = &c
	}
	return map[string]any{"items": items, "nextCursor": next}
}

func (s *handlers) feed(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	q := r.URL.Query()
	filter := q.Get("filter")
	if filter == "" {
		filter = "holdings"
	}
	scope, wantNews, wantFilings := "all", true, true
	switch filter {
	case "holdings", "starred", "all":
		scope = filter
	case "mine":
		scope = "mine"
	case "filings":
		wantNews = false
		scope = q.Get("scope") // "" → all filings; mine | holdings | starred
		if scope == "" {
			scope = "all"
		}
		if scope != "all" && scope != "mine" && scope != "holdings" && scope != "starred" {
			httpx.WriteError(w, http.StatusBadRequest, "scope must be all, mine, holdings or starred")
			return
		}
	default:
		httpx.WriteError(w, http.StatusBadRequest, "filter must be holdings, starred, all or filings")
		return
	}
	var instrument *int64
	if sym := strings.TrimSpace(q.Get("symbol")); sym != "" {
		id, err := s.instrumentID(ctx, sym)
		if err != nil {
			httpx.WriteError(w, http.StatusNotFound, "unknown symbol")
			return
		}
		instrument = &id
	}
	limit := limitParam(r, 30, 100)
	items, err := s.feedQuery(ctx, uid, scope, wantNews, wantFilings, instrument, beforeParam(r), limit)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, pageOf(items, limit))
}

func (s *handlers) instrumentID(ctx context.Context, sym string) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, `select id from instrument where upper(nse_symbol) = upper($1) or bse_code = $1
		order by (upper(nse_symbol) = upper($1)) desc nulls last limit 1`, sym).Scan(&id)
	return id, err
}

func (s *handlers) instrumentNews(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	id, err := s.instrumentID(ctx, chi.URLParam(r, "symbol"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "unknown symbol")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	limit := limitParam(r, 20, 100)
	items, err := s.feedQuery(ctx, uid, "all", true, true, &id, beforeParam(r), limit)
	if err != nil {
		fail(w, err)
		return
	}
	// upcoming board meetings / results dates (next 45 days)
	rows, err := s.Pool.Query(ctx, `select event_date, subject, exchange, url from upcoming_corporate_event
		where instrument_id = $1 and event_date between current_date and current_date + 45 order by event_date limit 5`, id)
	if err != nil {
		fail(w, err)
		return
	}
	type ev struct {
		Date     string  `json:"date"`
		Subject  string  `json:"subject"`
		Exchange string  `json:"exchange"`
		URL      *string `json:"url"`
	}
	events, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ev, error) {
		var e ev
		var d time.Time
		err := r.Scan(&d, &e.Subject, &e.Exchange, &e.URL)
		e.Date = d.Format("2006-01-02")
		return e, err
	})
	if err != nil {
		fail(w, err)
		return
	}
	out := pageOf(items, limit)
	out["upcoming"] = events
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *handlers) impact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad id")
		return
	}
	var (
		out                                    map[string]any
		newsID, filingID                       *int64
		instrumentID                           int64
		sym, name, dir, size, hor, conf, model string
		why, cx                                []byte
		apl, wn, ah, summary, ev               *string
		imp                                    *int16
		pub                                    *time.Time
		price                                  *float64
		created                                time.Time
	)
	err = s.Pool.QueryRow(ctx, `select ni.news_id, ni.filing_id, ni.instrument_id, coalesce(i.nse_symbol, i.bse_code, ''), i.name,
			ni.direction, ni.size, ni.horizon, ni.confidence, ni.why, ni.already_priced_in, ni.watch_next, ni.action_hint, ni.model,
			ni.summary, ni.importance, ni.event_type, ni.published_at, ni.price_at_news::float8, ni.context, ni.created_at
		from news_impact ni join instrument i on i.id = ni.instrument_id where ni.id = $1`, id).
		Scan(&newsID, &filingID, &instrumentID, &sym, &name, &dir, &size, &hor, &conf, &why, &apl, &wn, &ah, &model,
			&summary, &imp, &ev, &pub, &price, &cx, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "impact not found")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	label := ""
	if ev != nil {
		label = news.Events[*ev].Label
	}
	// The confidence scores live in context (no extra table); serve them on their own, not as "context the analyst saw".
	var score, pickScore any
	var cxm map[string]any
	if json.Unmarshal(cx, &cxm) == nil {
		score, pickScore = cxm["score"], cxm["pick_score"]
		delete(cxm, "score")
		delete(cxm, "pick_score")
		cx, _ = json.Marshal(cxm)
	}
	out = map[string]any{"score": score, "pickScore": pickScore, "id": id, "instrumentId": instrumentID, "symbol": sym, "name": name, "direction": dir, "size": size,
		"horizon": hor, "confidence": conf, "why": json.RawMessage(why), "alreadyPricedIn": apl, "watchNext": wn,
		"actionHint": ah, "model": model, "summary": summary, "importance": imp, "eventType": ev, "eventLabel": label,
		"publishedAt": pub, "priceAtNews": price, "context": json.RawMessage(cx), "createdAt": created}
	// the item itself (decorated like the feed)
	var items []feedItem
	if newsID != nil {
		items, err = s.itemByID(ctx, uid, "news", *newsID)
	} else if filingID != nil {
		items, err = s.itemByID(ctx, uid, "filing", *filingID)
	}
	if err != nil {
		fail(w, err)
		return
	}
	if len(items) > 0 {
		out["item"] = items[0]
	}
	var cd *time.Time
	var sr, ir, er *float64
	var dc *bool
	if err := s.Pool.QueryRow(ctx, `select check_date, (stock_return*100)::float8, (index_return*100)::float8, (excess_return*100)::float8, direction_correct
		from impact_check where impact_id = $1`, id).Scan(&cd, &sr, &ir, &er, &dc); err == nil {
		out["check"] = map[string]any{"checkDate": cd.Format("2006-01-02"), "stockReturnPct": sr, "indexReturnPct": ir,
			"excessReturnPct": er, "directionCorrect": dc}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *handlers) itemByID(ctx context.Context, uid uuid.UUID, kind string, id int64) ([]feedItem, error) {
	var rows pgx.Rows
	var err error
	if kind == "news" {
		rows, err = s.Pool.Query(ctx, `select 'news', id, title, url, source, publisher, published_at, summary, event_type, importance,
			sentiment, null::text, null::bigint, description from news_item where id = $1`, id)
	} else {
		rows, err = s.Pool.Query(ctx, `select 'filing', id, subject, url, exchange, null, published_at, summary, event_type, importance,
			null, category, instrument_id, body from filing where id = $1`, id)
	}
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (feedItem, error) {
		var it feedItem
		err := r.Scan(&it.Kind, &it.ID, &it.Title, &it.URL, &it.Source, &it.Publisher, &it.PublishedAt, &it.Summary,
			&it.EventType, &it.Importance, &it.Sentiment, &it.Category, &it.instrument, &it.detail)
		if it.EventType != nil {
			it.EventLabel = news.Events[*it.EventType].Label
		}
		it.Companies, it.Impacts = []company{}, []impactChip{}
		return it, err
	})
	if err != nil {
		return nil, err
	}
	return items, s.decorate(ctx, uid, items)
}

type scoreRow struct {
	Key        string   `json:"key"`
	Label      string   `json:"label"`
	Predicted  int      `json:"predicted"`
	Checked    int      `json:"checked"`
	Correct    int      `json:"correct"`
	AccuracyPc *float64 `json:"accuracyPct"`
	AvgExcess  *float64 `json:"avgExcessReturnPct"`
}

// scorecard: % of checked predictions whose direction matched the next-session move vs NIFTY 50.
// Neutral predictions count as correct when |excess| < 1% (see analytics/impact_check.py).
func (s *handlers) scorecard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days <= 0 || days > 3650 {
		days = 90
	}
	group := func(expr string) ([]scoreRow, error) {
		rows, err := s.Pool.Query(ctx, `select coalesce(`+expr+`, 'unknown') as k, count(*)::int,
				count(c.impact_id) filter (where c.direction_correct is not null)::int,
				count(*) filter (where c.direction_correct)::int,
				round(avg(c.excess_return * 100), 2)::float8
			from news_impact ni left join impact_check c on c.impact_id = ni.id
			where ni.created_at >= now() - make_interval(days => $1)
			group by 1 order by 2 desc`, days)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (scoreRow, error) {
			var x scoreRow
			err := r.Scan(&x.Key, &x.Predicted, &x.Checked, &x.Correct, &x.AvgExcess)
			if x.Checked > 0 {
				v := float64(int(float64(x.Correct)/float64(x.Checked)*1000+0.5)) / 10
				x.AccuracyPc = &v
			}
			x.Label = x.Key
			if e, ok := news.Events[x.Key]; ok {
				x.Label = e.Label
			}
			return x, err
		})
	}
	byEvent, err := group("ni.event_type")
	if err != nil {
		fail(w, err)
		return
	}
	byConf, err := group("ni.confidence")
	if err != nil {
		fail(w, err)
		return
	}
	byDir, err := group("ni.direction")
	if err != nil {
		fail(w, err)
		return
	}
	byModel, err := group("ni.model")
	if err != nil {
		fail(w, err)
		return
	}
	// Market-wide news picks are news_impact rows too, so impact_check scores them; split them out.
	byPick, err := group(`coalesce((select 'News pick · ' || p.suggestion from news_pick p where p.impact_id = ni.id), 'Not a pick')`)
	if err != nil {
		fail(w, err)
		return
	}
	overall := scoreRow{Key: "all", Label: "All predictions"}
	for _, x := range byEvent {
		overall.Predicted += x.Predicted
		overall.Checked += x.Checked
		overall.Correct += x.Correct
	}
	if overall.Checked > 0 {
		v := float64(int(float64(overall.Correct)/float64(overall.Checked)*1000+0.5)) / 10
		overall.AccuracyPc = &v
	}
	// latest checked predictions
	rows, err := s.Pool.Query(ctx, `select ni.id, coalesce(i.nse_symbol, i.bse_code, ''), coalesce(n.title, f.subject), ni.direction, ni.size,
			ni.confidence, coalesce(ni.event_type,'other'), c.check_date, (c.excess_return * 100)::float8, c.direction_correct
		from impact_check c join news_impact ni on ni.id = c.impact_id join instrument i on i.id = ni.instrument_id
		left join news_item n on n.id = ni.news_id left join filing f on f.id = ni.filing_id
		order by c.check_date desc, ni.id desc limit 20`)
	if err != nil {
		fail(w, err)
		return
	}
	type recent struct {
		ImpactID   int64    `json:"impactId"`
		Symbol     string   `json:"symbol"`
		Title      string   `json:"title"`
		Direction  string   `json:"direction"`
		Size       string   `json:"size"`
		Confidence string   `json:"confidence"`
		EventType  string   `json:"eventType"`
		CheckDate  string   `json:"checkDate"`
		ExcessPct  *float64 `json:"excessReturnPct"`
		Correct    *bool    `json:"directionCorrect"`
	}
	rec, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (recent, error) {
		var x recent
		var d time.Time
		err := r.Scan(&x.ImpactID, &x.Symbol, &x.Title, &x.Direction, &x.Size, &x.Confidence, &x.EventType, &d, &x.ExcessPct, &x.Correct)
		x.CheckDate = d.Format("2006-01-02")
		return x, err
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"days": days, "overall": overall, "byEventType": byEvent,
		"byConfidence": byConf, "byDirection": byDir, "byModel": byModel, "byNewsPick": byPick, "recent": rec})
}

func (s *handlers) sources(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Pool.Query(r.Context(), `select source_key, last_fetched_at, last_status, items_last from news_source_state
		where source_key not like 'gnews:%' order by source_key`)
	if err != nil {
		fail(w, err)
		return
	}
	type src struct {
		Key         string     `json:"key"`
		LastFetched *time.Time `json:"lastFetchedAt"`
		Status      *string    `json:"status"`
		Items       int        `json:"itemsLast"`
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (src, error) {
		var x src
		err := r.Scan(&x.Key, &x.LastFetched, &x.Status, &x.Items)
		return x, err
	})
	if err != nil {
		fail(w, err)
		return
	}
	var gn int
	_ = s.Pool.QueryRow(r.Context(), `select count(*) from news_source_state where source_key like 'gnews:%' and last_fetched_at > now() - interval '1 day'`).Scan(&gn)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"sources": out, "googleNewsCompanies24h": gn, "aiConfigured": aiConfigured()})
}

func aiConfigured() bool { return llm.Configured() }
