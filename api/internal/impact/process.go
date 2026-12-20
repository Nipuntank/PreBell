package impact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/llm"
	"prebell/api/internal/news"
)

// Processor runs the "relevant? → analyse → notify" half of the pipeline over stored items.
type Processor struct {
	Pool     *pgxpool.Pool
	Cal      TradingDays
	Loc      *time.Location
	Analyst  Analyst // nil = AI not configured (code-only alerts)
	MaxAI    int     // AI calls per run (keeps one cron tick short); default 6
	StaleAge time.Duration
	Now      func() time.Time
	OnlyNews []int64 // tests: restrict the run to these news_item ids (filings skipped)
	// OnlyUsers, tests: only these users count as watchers, so alerts and brief items go to no one else.
	OnlyUsers []uuid.UUID
}

// Stats is returned in job_run.detail.
type Stats struct {
	Items      int `json:"items"`
	Irrelevant int `json:"irrelevant"`
	Stale      int `json:"stale"`
	Analysed   int `json:"analysed"`
	AIFailed   int `json:"ai_failed"`
	NoAI       int `json:"no_ai"`
	Alerts     int `json:"alerts"`
	BriefItems int `json:"brief_items"`
	Deferred   int `json:"deferred"` // left for the next run (AI budget used up)
}

// pending is one news item or filing waiting to be processed.
type pending struct {
	Kind        string // news | filing
	ID          int64
	Title       string
	Body        string
	URL         string
	Source      string
	Ref         string // dedupe: url_hash or exchange:ref
	EventType   string
	Importance  int
	PublishedAt time.Time
	Instruments []int64
}

// Watcher is a user who holds and/or starred an instrument.
type Watcher struct {
	UserID  uuid.UUID
	Holder  bool
	Starred bool
}

func (p *Processor) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Run processes up to limit unprocessed items (oldest first).
func (p *Processor) Run(ctx context.Context, limit int) (Stats, error) {
	var st Stats
	if p.MaxAI == 0 {
		p.MaxAI = 6
	}
	if p.StaleAge == 0 {
		p.StaleAge = 24 * time.Hour
	}
	items, err := p.loadPending(ctx, limit)
	if err != nil {
		return st, err
	}
	aiCalls := 0
	for _, it := range items {
		st.Items++
		state, err := p.processOne(ctx, it, &st, &aiCalls)
		if errors.Is(err, errBudget) {
			st.Deferred++
			continue
		}
		if err != nil {
			return st, err
		}
		if err := p.markProcessed(ctx, it, state); err != nil {
			return st, err
		}
	}
	return st, nil
}

var errBudget = errors.New("ai budget used")

func (p *Processor) loadPending(ctx context.Context, limit int) ([]pending, error) {
	only := p.OnlyNews
	if only == nil {
		only = []int64{}
	}
	rows, err := p.Pool.Query(ctx, `
		select 'news', n.id, n.title, coalesce(n.description,''), n.url, n.source, n.url_hash, coalesce(n.event_type,'other'),
		       coalesce(n.importance,1), n.published_at,
		       coalesce((select array_agg(nc.instrument_id) from news_company nc where nc.news_id = n.id), '{}')
		from news_item n where n.processed_at is null and (cardinality($2::bigint[]) = 0 or n.id = any($2))
		union all
		select 'filing', f.id, f.subject, coalesce(f.body,''), coalesce(f.url,''), f.exchange, f.exchange || ':' || f.exchange_ref,
		       coalesce(f.event_type,'other'), coalesce(f.importance,1), f.published_at,
		       case when f.instrument_id is null then '{}'::bigint[] else array[f.instrument_id] end
		from filing f where f.processed_at is null and cardinality($2::bigint[]) = 0
		order by 10 asc
		limit $1`, limit, only)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (pending, error) {
		var x pending
		err := r.Scan(&x.Kind, &x.ID, &x.Title, &x.Body, &x.URL, &x.Source, &x.Ref, &x.EventType, &x.Importance, &x.PublishedAt, &x.Instruments)
		return x, err
	})
}

// Watchers returns holders and starrers of an instrument (each user once).
func Watchers(ctx context.Context, pool *pgxpool.Pool, instrumentID int64) ([]Watcher, error) {
	rows, err := pool.Query(ctx, `
		select u.id, bool_or(h), bool_or(s) from (
		  select user_id as id, true as h, false as s from holding where instrument_id = $1 and qty > 0
		  union all
		  select user_id, false, true from star where instrument_id = $1
		) u join app_user a on a.id = u.id and a.is_active
		group by u.id order by u.id`, instrumentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Watcher, error) {
		var w Watcher
		err := r.Scan(&w.UserID, &w.Holder, &w.Starred)
		return w, err
	})
}

func (p *Processor) processOne(ctx context.Context, it pending, st *Stats, aiCalls *int) (string, error) {
	if len(it.Instruments) == 0 {
		st.Irrelevant++
		return "irrelevant", nil
	}
	type target struct {
		id       int64
		symbol   string
		watchers []Watcher
		snap     *Snapshot
	}
	var targets []target
	for _, iid := range it.Instruments {
		ws, err := Watchers(ctx, p.Pool, iid)
		if err != nil {
			return "", err
		}
		if len(p.OnlyUsers) > 0 {
			ws = slices.DeleteFunc(ws, func(w Watcher) bool { return !slices.Contains(p.OnlyUsers, w.UserID) })
		}
		if len(ws) == 0 {
			continue
		}
		var sym string
		_ = p.Pool.QueryRow(ctx, `select coalesce(nse_symbol, bse_code, '') from instrument where id = $1`, iid).Scan(&sym)
		var snap *Snapshot
		if s, err := LoadSnapshot(ctx, p.Pool, iid); err == nil {
			snap = &s
		} else {
			slog.Warn("stock snapshot failed", "instrument", iid, "err", err)
		}
		targets = append(targets, target{iid, sym, ws, snap})
	}
	if len(targets) == 0 {
		st.Irrelevant++
		return "irrelevant", nil
	}
	if it.Kind == "filing" && it.Source == "BSE" && len(it.Instruments) == 1 {
		// Dual-listed companies file the same announcement on both exchanges: alert on the NSE copy.
		var dup bool
		_ = p.Pool.QueryRow(ctx, `select exists(select 1 from filing where exchange = 'NSE' and instrument_id = $1
			and event_type = $2 and published_at between $3::timestamptz - interval '1 day' and $3::timestamptz + interval '1 day')`,
			it.Instruments[0], it.EventType, it.PublishedAt).Scan(&dup)
		if dup {
			st.Irrelevant++
			return "irrelevant", nil
		}
	}
	if p.now().Sub(it.PublishedAt) > p.StaleAge {
		st.Stale++
		return "irrelevant", nil // too old to alert on (first run, backfill)
	}
	sess, err := SessionFor(ctx, p.Cal, it.PublishedAt, p.Loc)
	if err != nil {
		return "", err
	}
	state := "no_ai"
	if p.Analyst != nil {
		// Budget check before any work so a deferred item is retried whole on the next run.
		need := 0
		for _, t := range targets {
			if !p.hasImpact(ctx, it, t.id) {
				need++
			}
		}
		if need > 0 && *aiCalls+need > p.MaxAI && *aiCalls > 0 {
			return "", errBudget
		}
		state = "done"
	}
	for _, t := range targets {
		var a *Analysis
		var impactID *int64
		if p.Analyst != nil {
			an, id, err := p.analyse(ctx, it, t.id, sess, aiCalls)
			if err != nil {
				st.AIFailed++
				state = "failed"
				slog.Warn("impact analysis failed", "kind", it.Kind, "id", it.ID, "instrument", t.id, "err", err)
			} else {
				a, impactID = an, &id
				st.Analysed++
				if sc, err := ImpactScore(ctx, p.Pool, id, ScoreImpact); err == nil {
					a.Score = sc
				} else {
					slog.Warn("impact confidence score failed", "impact", id, "err", err)
				}
			}
		} else {
			st.NoAI++
		}
		for _, w := range t.watchers {
			adv := p.advise(ctx, t.id, t.symbol, w, a, t.snap)
			n, err := p.fanOut(ctx, it, t.id, t.symbol, w, a, impactID, adv)
			if err != nil {
				return "", err
			}
			st.Alerts += n
			if sess.Overnight {
				b, err := p.addBrief(ctx, it, t.symbol, w, a, adv, sess)
				if err != nil {
					return "", err
				}
				st.BriefItems += b
			}
		}
	}
	return state, nil
}

func (p *Processor) hasImpact(ctx context.Context, it pending, instrumentID int64) bool {
	col := "news_id"
	if it.Kind == "filing" {
		col = "filing_id"
	}
	var ok bool
	_ = p.Pool.QueryRow(ctx, `select exists(select 1 from news_impact where `+col+` = $1 and instrument_id = $2)`, it.ID, instrumentID).Scan(&ok)
	return ok
}

// analyse returns the stored analysis for news × company, creating it when missing (shared by all users).
func (p *Processor) analyse(ctx context.Context, it pending, instrumentID int64, sess Session, aiCalls *int) (*Analysis, int64, error) {
	if a, id, ok := p.loadImpact(ctx, it, instrumentID); ok {
		return a, id, nil
	}
	cx, err := BuildContext(ctx, p.Pool, instrumentID, it.EventType, it.PublishedAt)
	if err != nil {
		return nil, 0, err
	}
	*aiCalls++
	an, model, err := p.Analyst.Analyse(ctx, Input{Title: it.Title, Body: it.Body, Source: it.Source, IsFiling: it.Kind == "filing",
		EventType: it.EventType, Importance: it.Importance, PublishedAt: it.PublishedAt, Session: sess, Context: cx})
	if err != nil {
		return nil, 0, err
	}
	why, _ := json.Marshal(an.Why)
	cj, _ := json.Marshal(cx)
	var newsID, filingID *int64
	if it.Kind == "filing" {
		filingID = &it.ID
	} else {
		newsID = &it.ID
	}
	var id int64
	err = p.Pool.QueryRow(ctx, `insert into news_impact (news_id, filing_id, instrument_id, direction, size, horizon, confidence, why,
			already_priced_in, watch_next, action_hint, model, summary, importance, event_type, published_at, price_at_news, context)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		on conflict do nothing returning id`,
		newsID, filingID, instrumentID, an.Direction, an.Size, an.Horizon, an.Confidence, why, an.AlreadyPricedIn, an.WatchNext,
		an.ActionHint, model, an.Summary, an.Importance, an.EventType, it.PublishedAt, cx.PriceAtNews, cj).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		if a, id, ok := p.loadImpact(ctx, it, instrumentID); ok {
			return a, id, nil
		}
	}
	if err != nil {
		return nil, 0, err
	}
	// Item-level summary / importance / AI event type (when the rules said "other").
	table := "news_item"
	if it.Kind == "filing" {
		table = "filing"
	}
	if table == "news_item" {
		_, err = p.Pool.Exec(ctx, `update news_item set summary = coalesce(summary, $2), importance = greatest(coalesce(importance,1), $3),
			sentiment = coalesce(sentiment, $4),
			event_type = case when coalesce(event_type,'other') = 'other' then $5 else event_type end,
			event_method = case when coalesce(event_type,'other') = 'other' and $5 <> 'other' then 'ai' else event_method end
			where id = $1`, it.ID, an.Summary, an.Importance, an.Sentiment, an.EventType)
	} else {
		_, err = p.Pool.Exec(ctx, `update filing set summary = coalesce(summary, $2), importance = greatest(coalesce(importance,1), $3),
			event_type = case when coalesce(event_type,'other') = 'other' then $4 else event_type end,
			event_method = case when coalesce(event_type,'other') = 'other' and $4 <> 'other' then 'ai' else event_method end
			where id = $1`, it.ID, an.Summary, an.Importance, an.EventType)
	}
	return &an, id, err
}

func (p *Processor) loadImpact(ctx context.Context, it pending, instrumentID int64) (*Analysis, int64, bool) {
	col := "news_id"
	if it.Kind == "filing" {
		col = "filing_id"
	}
	var a Analysis
	var id int64
	var why []byte
	var summary, apl, wn, ah, ev *string
	var imp *int16
	err := p.Pool.QueryRow(ctx, `select id, direction, size, horizon, confidence, why, already_priced_in, watch_next, action_hint,
		summary, importance, event_type from news_impact where `+col+` = $1 and instrument_id = $2`, it.ID, instrumentID).
		Scan(&id, &a.Direction, &a.Size, &a.Horizon, &a.Confidence, &why, &apl, &wn, &ah, &summary, &imp, &ev)
	if err != nil {
		return nil, 0, false
	}
	_ = json.Unmarshal(why, &a.Why)
	a.AlreadyPricedIn, a.WatchNext, a.ActionHint, a.Summary, a.EventType = deref(apl), deref(wn), deref(ah), deref(summary), deref(ev)
	if imp != nil {
		a.Importance = int(*imp)
	}
	return &a, id, true
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (p *Processor) markProcessed(ctx context.Context, it pending, state string) error {
	table := "news_item"
	if it.Kind == "filing" {
		table = "filing"
	}
	_, err := p.Pool.Exec(ctx, `update `+table+` set processed_at = now(), impact_state = $2 where id = $1`, it.ID, state)
	return err
}

// ---- outbox ----

// Alert is the alert_event row for one user (exported for tests).
type Alert struct {
	Kind      string
	Severity  string
	DedupeKey string
	Message   string
	Payload   map[string]any
}

// BuildAlert formats one user's alert. Buttons follow Phase 3's action grammar (more:SYM, mute:SYM,
// url:/path).
func BuildAlert(itKind, title, body, srcURL, source, ref, eventType, symbol string, published time.Time, loc *time.Location,
	w Watcher, a *Analysis, impactID *int64) Alert {
	isFiling := itKind == "filing"
	ev := eventType
	if a != nil && (ev == "" || ev == news.EvOther) && a.EventType != "" {
		ev = a.EventType
	}
	size := ""
	if a != nil {
		size = a.Size
	}
	sev := Severity(ev, size, w.Holder, isFiling)
	label := news.Events[ev].Label
	if label == "" {
		label = "News"
	}
	kind := "news_impact"
	if isFiling && a == nil {
		kind = "filing"
	}
	titleLine := symbol + " · " + label
	lines := []string{title}
	if a != nil {
		lines = append(lines, fmt.Sprintf("Impact: %s · %s · %s · confidence %s", a.Direction, SizeLabel(a.Size), HorizonLabel(a.Horizon), a.Confidence))
		if a.Score != nil {
			lines = append(lines, a.Score.Line())
		}
		if a.Summary != "" && a.Summary != title {
			lines = append(lines, a.Summary)
		}
		for _, wy := range a.Why {
			lines = append(lines, "• "+wy)
		}
		if a.AlreadyPricedIn != "" {
			lines = append(lines, "Priced in: "+a.AlreadyPricedIn)
		}
		if a.WatchNext != "" {
			lines = append(lines, "Watch: "+a.WatchNext)
		}
	} else if isFiling && body != "" && !strings.EqualFold(strings.TrimSpace(body), strings.TrimSpace(title)) {
		lines = append(lines, clip(body, 280))
	}
	rel := "You hold " + symbol
	if !w.Holder {
		rel = "On your review list"
	}
	srcName := source
	if isFiling {
		srcName = source + " filing"
	}
	lines = append(lines, fmt.Sprintf("%s · %s, %s IST", rel, srcName, published.In(loc).Format("2 Jan 15:04")))

	site := "url:/news?symbol=" + symbol
	if impactID != nil {
		site = fmt.Sprintf("url:/news/impact/%d", *impactID)
	}
	buttons := []map[string]string{
		{"text": "Full analysis", "action": "more:" + symbol},
		{"text": "Open on website", "action": site},
		{"text": "Mute " + symbol + " 1 day", "action": "mute:" + symbol},
	}
	if srcURL != "" {
		buttons = append(buttons, map[string]string{"text": "Source", "action": "url:" + srcURL})
	}
	msg := titleLine + "\n" + strings.Join(lines, "\n")
	return Alert{
		Kind: kind, Severity: sev,
		// one alert per story per user (§19 de-duplication)
		DedupeKey: itKind + ":" + ref,
		Message:   msg,
		Payload:   map[string]any{"title": titleLine, "lines": lines, "buttons": buttons, "url": srcURL},
	}
}

// advise: this watcher's What to do / Stock check / Good time to buy (nil when the position can't be
// read — the alert then goes out without it rather than not at all).
func (p *Processor) advise(ctx context.Context, instrumentID int64, symbol string, w Watcher, a *Analysis, snap *Snapshot) *Advice {
	in := AdviceInputs{Symbol: symbol, Relation: RelStarred}
	if w.Holder {
		in.Relation = RelHeld
	}
	if a != nil {
		in.Direction, in.Size, in.AIConfidence, in.Watch = a.Direction, a.Size, a.Confidence, a.WatchNext
		if a.Score != nil {
			in.Score = a.Score.Value
		}
	}
	adv, err := AdviseUser(ctx, p.Pool, p.Loc, w.UserID, instrumentID, in, snap)
	if err != nil {
		slog.Warn("news advice failed", "instrument", instrumentID, "user", w.UserID, "err", err)
		return nil
	}
	return &adv
}

// InsertAdvice puts the advice lines after the "Confidence: …" line, else after "Impact: …", else
// after the headline (lines[0]) — the card order (docs/telegram.md §8).
func InsertAdvice(lines []string, add []string) []string {
	if len(add) == 0 {
		return lines
	}
	at := -1
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "Confidence: ") {
			at = i
			break
		}
		if strings.HasPrefix(l, "Impact: ") && at < 0 {
			at = i
		}
	}
	if at < 0 {
		at = min(0, len(lines)-1)
	}
	out := make([]string, 0, len(lines)+len(add))
	out = append(out, lines[:at+1]...)
	out = append(out, add...)
	return append(out, lines[at+1:]...)
}

// WithAdvice returns the alert with the advice lines in its payload and message.
func (al Alert) WithAdvice(adv *Advice) Alert {
	if adv == nil {
		return al
	}
	lines, _ := al.Payload["lines"].([]string)
	title, _ := al.Payload["title"].(string)
	lines = InsertAdvice(lines, adv.Lines())
	pl := make(map[string]any, len(al.Payload))
	for k, v := range al.Payload {
		pl[k] = v
	}
	pl["lines"] = lines
	al.Payload = pl
	al.Message = title + "\n" + strings.Join(lines, "\n")
	return al
}

func (p *Processor) fanOut(ctx context.Context, it pending, instrumentID int64, symbol string, w Watcher, a *Analysis, impactID *int64, adv *Advice) (int, error) {
	al := BuildAlert(it.Kind, it.Title, it.Body, it.URL, it.Source, it.Ref, it.EventType, symbol, it.PublishedAt, p.Loc, w, a, impactID).
		WithAdvice(adv)
	pj, _ := json.Marshal(al.Payload)
	tag, err := p.Pool.Exec(ctx, `insert into alert_event (user_id, kind, severity, dedupe_key, message, payload, instrument_id, impact_id, status)
		values ($1,$2,$3,$4,$5,$6,$7,$8,'queued') on conflict (user_id, dedupe_key) do nothing`,
		w.UserID, al.Kind, al.Severity, al.DedupeKey, al.Message, pj, instrumentID, impactID)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// addBrief puts overnight news into the next morning brief (section 'news'), once per user × story.
func (p *Processor) addBrief(ctx context.Context, it pending, symbol string, w Watcher, a *Analysis, adv *Advice, sess Session) (int, error) {
	text := it.Title
	if a != nil {
		text += fmt.Sprintf(" — %s, %s", a.Direction, SizeLabel(a.Size))
		if a.Score != nil {
			text += fmt.Sprintf(" · confidence %d/100", a.Score.Value)
		}
	}
	ref := it.Kind + ":" + it.Ref
	prio := 5
	if a != nil && a.Size == "large" {
		prio = 2
	} else if it.Kind == "filing" {
		prio = 4
	}
	c := map[string]any{"text": text, "symbol": symbol, "ref": ref, "url": it.URL}
	if adv != nil {
		c["action"] = adv.Action // the brief line shows "👉 HOLD"
	}
	content, _ := json.Marshal(c)
	tag, err := p.Pool.Exec(ctx, `insert into brief_item (user_id, brief_kind, brief_date, section, priority, content)
		select $1, 'morning', $2, 'news', $3, $4
		where not exists (select 1 from brief_item where user_id = $1 and brief_kind = 'morning' and brief_date = $2
		                  and section = 'news' and content->>'ref' = $5)`,
		w.UserID, sess.NextSession.Format("2006-01-02"), prio, content, ref)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// NewAIAnalyst returns an analyst when ANTHROPIC_API_KEY is set, else (nil, llm.ErrNotConfigured).
func NewAIAnalyst(db llm.Execer) (*AIAnalyst, error) {
	c, err := llm.New(db)
	if err != nil {
		return nil, err
	}
	return &AIAnalyst{C: c}, nil
}
