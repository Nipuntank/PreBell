package newspicks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"prebell/api/internal/impact"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/news"
	"prebell/api/internal/telegram"
)

// Disclaimer ends every pick alert.
const Disclaimer = "Ideas to check, not advice. Signals are not yet validated."

// AlertKind is alert_event.kind for pick alerts.
const AlertKind = "news_pick"

// Runner is one cron run.
type Runner struct {
	Pool    *pgxpool.Pool
	Cal     impact.TradingDays
	Loc     *time.Location
	Analyst impact.Analyst // nil = AI not configured → only the code pre-filter runs, job skipped
	Cfg     Config
	Now     func() time.Time
	// tests: restrict the run to these news_item ids (filings skipped) and these recipients
	OnlyNews  []int64
	OnlyUsers []uuid.UUID
}

type Stats struct {
	Screened   int `json:"screened"`
	Ineligible int `json:"ineligible"`
	Duplicate  int `json:"duplicate"`
	Eligible   int `json:"eligible"`
	AICalls    int `json:"ai_calls"`
	AIUsedDay  int `json:"ai_used_today"`
	AIFailed   int `json:"ai_failed"`
	Reused     int `json:"reused_impacts"`
	Capped     int `json:"capped"`
	Deferred   int `json:"deferred"`
	Picks      int `json:"picks"`
	Alerts     int `json:"alerts"`
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now().In(r.Loc)
	}
	return time.Now().In(r.Loc)
}

type itemKey struct {
	kind string
	id   int64
}

// Run screens unchecked stories, analyses the best ones within the caps and creates picks + alerts.
func (r *Runner) Run(ctx context.Context) (Stats, error) {
	var st Stats
	cfg := r.Cfg
	if cfg.PerRun == 0 && cfg.DailyCap == 0 && cfg.MaxAge == 0 {
		cfg = DefaultConfig()
	}
	now := r.now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, r.Loc)
	cands, err := r.load(ctx, now, cfg.MaxAge, dayStart)
	if err != nil {
		return st, err
	}

	// 1. code pre-filter (always runs, even without AI): each story is decided once.
	byItem := map[itemKey][]Candidate{}
	var order []itemKey
	for _, c := range cands {
		k := itemKey{c.Kind, c.ID}
		if _, ok := byItem[k]; !ok {
			order = append(order, k)
		}
		byItem[k] = append(byItem[k], c)
	}
	var eligible []Candidate
	for _, k := range order {
		st.Screened++
		var ok []Candidate
		reason := "ineligible"
		for _, c := range byItem[k] {
			if e, why := Eligible(c, now, cfg.MaxAge); e {
				ok = append(ok, c)
			} else if why == "duplicate" {
				reason = why
			}
		}
		if len(ok) == 0 {
			if reason == "duplicate" {
				st.Duplicate++
			} else {
				st.Ineligible++
			}
			if err := r.mark(ctx, k, reason); err != nil {
				return st, err
			}
			continue
		}
		if len(ok) > 2 {
			Rank(ok)
			ok = ok[:2] // at most two companies per story
		}
		eligible = append(eligible, ok...)
	}
	st.Eligible = len(eligible)
	if r.Analyst == nil {
		return st, jobrun.Skip(fmt.Sprintf("news picks skipped: AI not configured (%d stories screened, %d eligible waiting)", st.Screened, st.Eligible))
	}
	if cfg.DailyCap == 0 {
		return st, jobrun.Skip("news picks switched off (NEWS_PICKS_DAILY_CAP=0)")
	}

	// 2. plan within the daily + per-run caps (best first, one story per stock per run), then execute.
	used, err := r.aiUsedSince(ctx, dayStart)
	if err != nil {
		return st, err
	}
	st.AIUsedDay = used
	state := map[itemKey]string{}
	deferred := map[itemKey]bool{}
	for _, step := range PlanRun(eligible, used, cfg) {
		c := step.C
		k := itemKey{c.Kind, c.ID}
		switch step.Act {
		case ActLater:
			deferred[k] = true // next tick (per-run cap, or another story on the same stock goes first)
			continue
		case ActCapped:
			st.Capped++
			setState(state, k, "capped")
			continue
		}
		sess, err := impact.SessionFor(ctx, r.Cal, c.PublishedAt, r.Loc)
		if err != nil {
			return st, err
		}
		prefix := "reused_"
		a, impactID, ok := r.loadImpact(ctx, c)
		if ok {
			st.Reused++
		} else {
			prefix = "ai_"
			st.AICalls++
			a, impactID, err = r.analyse(ctx, c, sess)
			if err != nil {
				st.AIFailed++
				setState(state, k, "ai_failed")
				slog.Warn("news pick analysis failed", "kind", c.Kind, "id", c.ID, "symbol", c.Symbol, "err", err)
				continue
			}
		}
		if !Material(a) {
			setState(state, k, prefix+"not_material")
			continue
		}
		// The score and the stock check come first: the pick's call (stored, shown everywhere) is the
		// same rule as every news card's What to do (impact.Advise), so they can't disagree.
		if impactID != 0 {
			if sc, err := impact.ImpactScore(ctx, r.Pool, impactID, impact.ScorePick); err == nil {
				a.Score = sc
			} else {
				slog.Warn("news pick confidence score failed", "impact", impactID, "err", err)
			}
		}
		snap, err := impact.LoadSnapshot(ctx, r.Pool, c.InstrumentID)
		if err != nil {
			slog.Warn("news pick stock snapshot failed", "instrument", c.InstrumentID, "err", err)
		}
		call, adv := PickAdvice(a, c.Symbol, snap)
		price, created, err := r.createPick(ctx, c, a, call, impactID, sess, now)
		if err != nil {
			return st, err
		}
		setState(state, k, prefix+"picked")
		if !created {
			continue
		}
		st.Picks++
		n, err := r.fanOut(ctx, c, a, call, adv, impactID, price, sess, now, dayStart, cfg)
		if err != nil {
			return st, err
		}
		st.Alerts += n
	}
	for k, s := range state {
		if deferred[k] && !strings.HasPrefix(s, "ai_") {
			continue // the story's other company is still waiting: decide the story next tick
		}
		if err := r.mark(ctx, k, s); err != nil {
			return st, err
		}
	}
	st.Deferred = len(deferred)
	return st, nil
}

// stateScore: every AI state outranks every non-AI state, so the daily-cap count (pick_state like
// 'ai%') never loses a call; otherwise a pick beats "not material" beats a skip.
var stateScore = map[string]int{"ai_picked": 9, "ai_not_material": 8, "ai_failed": 7, "reused_picked": 6,
	"reused_not_material": 5, "capped": 3, "duplicate": 2, "ineligible": 1}

// setState keeps the highest-scoring state per story (a story may cover two companies).
func setState(m map[itemKey]string, k itemKey, s string) {
	if cur, ok := m[k]; ok && stateScore[cur] >= stateScore[s] {
		return
	}
	m[k] = s
}

func (r *Runner) load(ctx context.Context, now time.Time, maxAge time.Duration, dayStart time.Time) ([]Candidate, error) {
	rows, err := r.Pool.Query(ctx, `
		with items as (
		  select 'news'::text as kind, n.id, n.title, coalesce(n.description, '') as body, n.url, n.source, n.url_hash as ref,
		         coalesce(n.event_type, 'other') as ev, coalesce(n.importance, 1)::int as imp, n.published_at, nc.instrument_id
		  from news_item n join news_company nc on nc.news_id = n.id
		  where n.pick_checked_at is null and n.published_at >= $1 and n.published_at <= $3
		    and (cardinality($4::bigint[]) = 0 or n.id = any($4))
		  union all
		  select 'filing', f.id, f.subject, coalesce(f.body, ''), coalesce(f.url, ''), f.exchange, f.exchange || ':' || f.exchange_ref,
		         coalesce(f.event_type, 'other'), coalesce(f.importance, 1)::int, f.published_at, f.instrument_id
		  from filing f where f.pick_checked_at is null and f.published_at >= $1 and f.published_at <= $3 and f.instrument_id is not null
		    and cardinality($4::bigint[]) = 0
		)
		select it.kind, it.id, it.title, it.body, it.url, it.source, it.ref, it.ev, it.imp, it.published_at, it.instrument_id,
		  coalesce(i.nse_symbol, i.bse_code, ''), coalesce(i.mcap_bucket, ''), i.is_nifty500, (i.kind = 'stock' and i.is_active),
		  case when it.kind = 'news' then (select count(*) from news_company x where x.news_id = it.id) else 1 end::int,
		  exists (select 1 from news_impact ni where ni.instrument_id = it.instrument_id
		          and ((it.kind = 'news' and ni.news_id = it.id) or (it.kind = 'filing' and ni.filing_id = it.id))),
		  exists (select 1 from news_pick p where p.instrument_id = it.instrument_id and p.pick_date = $2::date),
		  (it.kind = 'filing' and it.source = 'BSE' and exists (select 1 from filing f2 where f2.exchange = 'NSE'
		     and f2.instrument_id = it.instrument_id and coalesce(f2.event_type, 'other') = it.ev
		     and f2.published_at between it.published_at - interval '1 day' and it.published_at + interval '1 day'))
		from items it join instrument i on i.id = it.instrument_id
		order by it.published_at, it.kind, it.id
		limit 2000`, now.Add(-maxAge), dayStart.Format("2006-01-02"), now, nonNil(r.OnlyNews))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Candidate, error) {
		var c Candidate
		err := row.Scan(&c.Kind, &c.ID, &c.Title, &c.Body, &c.URL, &c.Source, &c.Ref, &c.EventType, &c.Importance, &c.PublishedAt,
			&c.InstrumentID, &c.Symbol, &c.MCap, &c.Nifty500, &c.Listed, &c.Companies, &c.HasImpact, &c.PickedToday, &c.DupFiling)
		return c, err
	})
}

func nonNil(x []int64) []int64 {
	if x == nil {
		return []int64{}
	}
	return x
}

func nonNilU(x []uuid.UUID) []uuid.UUID {
	if x == nil {
		return []uuid.UUID{}
	}
	return x
}

func (r *Runner) mark(ctx context.Context, k itemKey, state string) error {
	table := "news_item"
	if k.kind == "filing" {
		table = "filing"
	}
	_, err := r.Pool.Exec(ctx, `update `+table+` set pick_state = $2, pick_checked_at = now() where id = $1`, k.id, state)
	return err
}

func (r *Runner) aiUsedSince(ctx context.Context, since time.Time) (int, error) {
	var n int
	err := r.Pool.QueryRow(ctx, `select (select count(*) from news_item where pick_state like 'ai%' and pick_checked_at >= $1)
		+ (select count(*) from filing where pick_state like 'ai%' and pick_checked_at >= $1)`, since).Scan(&n)
	return n, err
}

func col(kind string) string {
	if kind == "filing" {
		return "filing_id"
	}
	return "news_id"
}

func (r *Runner) loadImpact(ctx context.Context, c Candidate) (impact.Analysis, int64, bool) {
	var a impact.Analysis
	var id int64
	var why []byte
	var summary *string
	err := r.Pool.QueryRow(ctx, `select id, direction, size, horizon, confidence, why, summary from news_impact
		where `+col(c.Kind)+` = $1 and instrument_id = $2`, c.ID, c.InstrumentID).
		Scan(&id, &a.Direction, &a.Size, &a.Horizon, &a.Confidence, &why, &summary)
	if err != nil {
		return a, 0, false
	}
	_ = json.Unmarshal(why, &a.Why)
	if summary != nil {
		a.Summary = *summary
	}
	return a, id, true
}

// analyse runs the existing impact analyst and stores a shared news_impact row (same shape as the
// Phase 4 processor, so the impact page, scorecard and impact_check job all see it). Importance is
// capped at 3 so impact.ModelFor picks the fast model (cost control).
func (r *Runner) analyse(ctx context.Context, c Candidate, sess impact.Session) (impact.Analysis, int64, error) {
	cx, err := impact.BuildContext(ctx, r.Pool, c.InstrumentID, c.EventType, c.PublishedAt)
	if err != nil {
		return impact.Analysis{}, 0, err
	}
	in := impact.Input{Title: c.Title, Body: c.Body, Source: c.Source, IsFiling: c.Kind == "filing", EventType: c.EventType,
		Importance: min(c.Importance, 3), PublishedAt: c.PublishedAt, Session: sess, Context: cx}
	an, model, err := r.Analyst.Analyse(ctx, in)
	if err != nil {
		return impact.Analysis{}, 0, err
	}
	why, _ := json.Marshal(an.Why)
	cj, _ := json.Marshal(cx)
	var newsID, filingID *int64
	if c.Kind == "filing" {
		filingID = &c.ID
	} else {
		newsID = &c.ID
	}
	var id int64
	err = r.Pool.QueryRow(ctx, `insert into news_impact (news_id, filing_id, instrument_id, direction, size, horizon, confidence, why,
			already_priced_in, watch_next, action_hint, model, summary, importance, event_type, published_at, price_at_news, context)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		on conflict do nothing returning id`,
		newsID, filingID, c.InstrumentID, an.Direction, an.Size, an.Horizon, an.Confidence, why, an.AlreadyPricedIn, an.WatchNext,
		an.ActionHint, model, an.Summary, an.Importance, an.EventType, c.PublishedAt, cx.PriceAtNews, cj).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		if a, id, ok := r.loadImpact(ctx, c); ok {
			return a, id, nil
		}
	}
	return an, id, err
}

// PickWhy is the stored one-paragraph reason.
func PickWhy(a impact.Analysis) string {
	parts := []string{}
	if s := strings.TrimSpace(a.Summary); s != "" {
		parts = append(parts, s)
	}
	for i, w := range a.Why {
		if i == 2 {
			break
		}
		parts = append(parts, strings.TrimSpace(w))
	}
	s := strings.Join(parts, " · ")
	if r := []rune(s); len(r) > 600 {
		s = string(r[:599]) + "…"
	}
	return s
}

// createPick stores the pick (one per stock per day) and returns its price_at_pick and whether it is new.
func (r *Runner) createPick(ctx context.Context, c Candidate, a impact.Analysis, call string, impactID int64, sess impact.Session, now time.Time) (*float64, bool, error) {
	var price *float64
	src := ""
	var live float64
	var qa time.Time
	if err := r.Pool.QueryRow(ctx, `select ltp::float8, quoted_at from quote_latest where instrument_id = $1`, c.InstrumentID).Scan(&live, &qa); err == nil &&
		qa.In(r.Loc).Format("2006-01-02") == now.Format("2006-01-02") {
		price, src = &live, "live"
	} else {
		var cl float64
		if err := r.Pool.QueryRow(ctx, `select close::float8 from instrument_stat where instrument_id = $1`, c.InstrumentID).Scan(&cl); err == nil {
			price, src = &cl, "close"
		}
	}
	var newsID, filingID, imp *int64
	if c.Kind == "filing" {
		filingID = &c.ID
	} else {
		newsID = &c.ID
	}
	if impactID != 0 {
		imp = &impactID
	}
	var srcArg any
	if src != "" {
		srcArg = src
	}
	var id int64
	err := r.Pool.QueryRow(ctx, `insert into news_pick (pick_date, instrument_id, impact_id, news_id, filing_id, title, event_type,
			direction, size, confidence, suggestion, horizon, why, price_at_pick, price_source, published_at)
		values ($1::date, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		on conflict do nothing returning id`,
		now.Format("2006-01-02"), c.InstrumentID, imp, newsID, filingID, c.Title, c.EventType, a.Direction, a.Size, a.Confidence,
		call, Horizon(a.Horizon, sess, now), PickWhy(a), price, srcArg, c.PublishedAt).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return price, err == nil, err
}

var horizonLabel = map[string]string{"today": "Today", "tomorrow": "Tomorrow", "weeks": "Next few weeks"}

// BuildAlert formats the pick alert. Title + lines stay plain text (website alert list, brief digest
// line); payload.html is the Telegram message — the shared telegram.NewsCard (docs/telegram.md §8). The
// pick's call is its What to do line (buy → CONSIDER BUYING, watch → WAIT & WATCH, avoid → AVOID FOR NOW),
// so the card carries one call only:
//
//	🔔 <b>TATAPOWER · Order win / contract</b>
//	<i>News pick · Market-wide pick · Business Standard · 3 Dec, 6:35 pm</i>
//
//	<b>Tata Power secures 40-year SJVN contract for 330-MW storage plant</b>
//
//	🟢 Impact: <b>Positive ▲ · Medium (1–3%)</b> · Today · Confidence High
//	🎯 Confidence score: <b>71/100</b> ●●●●○
//	👉 <b>What to do:</b> 🟢 <b>CONSIDER BUYING</b> — …
//	📊 <b>Stock check:</b> PreBell score 66/100 · Signal Buy, buy zone … · …
//	⏱️ <b>Good time to buy?</b> 🟢 <b>Yes, looks attractive</b> — …
//	<blockquote expandable><b>Why it matters for TATAPOWER:</b> summary
//	• reason …</blockquote>
//	💰 Price at pick <b>₹323.05</b>
//	<a href="…">Read article</a>
//	<i>Ideas to check, not advice. Signals are not yet validated.</i>
//
// a.Score (the pick's confidence score) is optional: without it the AI's word is shown. adv is
// PickAdvice's result; a zero Advice falls back to the bare call.
func BuildAlert(c Candidate, a impact.Analysis, call string, adv impact.Advice, horizon string, price *float64, loc *time.Location) (string, telegram.Payload) {
	if adv.Action == "" || CallOf(adv.Action) != call {
		adv = impact.Advice{Action: ActionOf(call)}
	}
	label := news.Events[c.EventType].Label
	if label == "" {
		label = "News"
	}
	src := telegram.SourceLabel(c.Source)
	when := telegram.When(c.PublishedAt.In(loc))
	impactPlain := fmt.Sprintf("Impact: %s · %s · %s · Confidence %s", telegram.Cap(a.Direction), telegram.Cap(impact.SizeLabel(a.Size)),
		horizonLabel[horizon], telegram.Cap(a.Confidence))
	title := fmt.Sprintf("News pick · %s · %s", c.Symbol, strings.ToUpper(call))
	lines := []string{label + ": " + c.Title, impactPlain}
	if a.Score != nil {
		lines = append(lines, a.Score.Line())
	}
	if adv.Buy != "" {
		lines = append(lines, adv.Lines()...)
	} else {
		lines = append(lines, adv.ActionLine())
	}
	if w := PickWhy(a); w != "" {
		lines = append(lines, w)
	}
	var extra []string
	if price != nil {
		p := telegram.INR(decimal.NewFromFloat(*price), 2)
		lines = append(lines, "Price at pick: "+p)
		extra = append(extra, "💰 Price at pick <b>"+p+"</b>")
	}
	lines = append(lines, fmt.Sprintf("Market-wide pick · %s · %s", src, when), Disclaimer)

	score, scoreWhy := 0, ""
	if a.Score != nil {
		score, scoreWhy = a.Score.Value, a.Score.Why
	}
	why := a.Why
	if len(why) > 4 {
		why = why[:4]
	}
	buyQ := ""
	if adv.Buy != "" {
		buyQ = "Good time to buy"
	}
	html := telegram.NewsCard{
		Symbol: c.Symbol, Direction: a.Direction, Size: impact.SizeLabel(a.Size), Headline: c.Title,
		Kicker: "🔔 News pick", Event: label, Horizon: strings.ToLower(horizonLabel[horizon]), Confidence: a.Confidence,
		Score: score, ScoreWhy: scoreWhy,
		Action: adv.Action, ActionWhy: adv.Reason, StockCheck: adv.StockCheck, BuyQ: buyQ, Buy: adv.Buy, BuyWhy: adv.BuyReason,
		Summary: telegram.Clip(a.Summary, 400), Why: why, Extra: extra,
		Relation: "Market-wide pick", Source: src, URL: c.URL, When: when, Disclaimer: Disclaimer,
	}.HTML()
	buttons := []telegram.Button{
		{Text: "Full analysis", Action: "more:" + c.Symbol},
		{Text: "Open news picks", Action: "url:/news?tab=picks"},
		{Text: "Star " + c.Symbol, Action: "star:" + c.Symbol},
		{Text: "Mute " + c.Symbol + " 1 day", Action: "mute:" + c.Symbol},
	}
	return title + "\n" + strings.Join(lines, "\n"), telegram.Payload{Title: title, Lines: lines, Buttons: buttons, URL: c.URL, HTML: html}
}

// RenderPick rebuilds a stored pick's alert (message + payload) from news_pick, its news_impact row
// and the story — e.g. to re-render alerts still queued after a format change.
func RenderPick(ctx context.Context, pool *pgxpool.Pool, pickID int64, loc *time.Location) (string, telegram.Payload, error) {
	var c Candidate
	var a impact.Analysis
	var horizon, pickWhy, call string
	var price *float64
	var impactID *int64
	err := pool.QueryRow(ctx, `select coalesce(i.nse_symbol, i.bse_code, ''), p.title, p.event_type, p.published_at,
			coalesce(n.url, f.url, ''), coalesce(n.source, f.exchange, ''), case when p.filing_id is null then 'news' else 'filing' end,
			p.direction, p.size, p.confidence, p.horizon, coalesce(p.why, ''), p.price_at_pick::float8, p.impact_id, p.suggestion
		from news_pick p join instrument i on i.id = p.instrument_id
		left join news_item n on n.id = p.news_id left join filing f on f.id = p.filing_id
		where p.id = $1`, pickID).
		Scan(&c.Symbol, &c.Title, &c.EventType, &c.PublishedAt, &c.URL, &c.Source, &c.Kind, &a.Direction, &a.Size, &a.Confidence,
			&horizon, &pickWhy, &price, &impactID, &call)
	if err != nil {
		return "", telegram.Payload{}, err
	}
	if impactID != nil {
		var why []byte
		var summary *string
		if err := pool.QueryRow(ctx, `select why, summary from news_impact where id = $1`, *impactID).Scan(&why, &summary); err == nil {
			_ = json.Unmarshal(why, &a.Why)
			if summary != nil {
				a.Summary = *summary
			}
		}
	}
	if a.Summary == "" && len(a.Why) == 0 {
		a.Summary = pickWhy
	}
	if impactID != nil {
		a.Score, _ = impact.StoredScore(ctx, pool, *impactID, "pick_score")
	}
	// Today's stock check; the stored call wins (BuildAlert drops advice that disagrees with it).
	var instrumentID int64
	_ = pool.QueryRow(ctx, `select instrument_id from news_pick where id = $1`, pickID).Scan(&instrumentID)
	snap, _ := impact.LoadSnapshot(ctx, pool, instrumentID)
	_, adv := PickAdvice(a, c.Symbol, snap)
	msg, pl := BuildAlert(c, a, call, adv, horizon, price, loc)
	return msg, pl, nil
}

func (r *Runner) fanOut(ctx context.Context, c Candidate, a impact.Analysis, call string, adv impact.Advice, impactID int64, price *float64, sess impact.Session, now, dayStart time.Time, cfg Config) (int, error) {
	rows, err := r.Pool.Query(ctx, `
		select u.id,
		  coalesce(nc.enabled and nc.news_picks, true),
		  exists (select 1 from holding h where h.user_id = u.id and h.instrument_id = $1 and h.qty > 0)
		    or exists (select 1 from star s where s.user_id = u.id and s.instrument_id = $1),
		  exists (select 1 from alert_event e where e.user_id = u.id and e.dedupe_key = $2),
		  (select count(*) from alert_event e where e.user_id = u.id and e.kind = $3 and e.created_at >= $4)::int
		from app_user u join profile p on p.user_id = u.id and p.telegram_chat_id is not null
		left join notification_channel nc on nc.user_id = u.id and nc.channel = 'telegram'
		where u.is_active and (cardinality($5::uuid[]) = 0 or u.id = any($5)) order by u.id`,
		c.InstrumentID, c.Kind+":"+c.Ref, AlertKind, dayStart, nonNilU(r.OnlyUsers))
	if err != nil {
		return 0, err
	}
	rs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Recipient, error) {
		x := Recipient{Linked: true}
		err := row.Scan(&x.UserID, &x.OptedIn, &x.Watcher, &x.GotStoryAlert, &x.SentToday)
		return x, err
	})
	if err != nil {
		return 0, err
	}
	users := Recipients(rs, cfg.PerUserDaily)
	if len(users) == 0 {
		return 0, nil
	}
	var imp *int64
	if impactID != 0 {
		imp = &impactID
	}
	msg, payload := BuildAlert(c, a, call, adv, Horizon(a.Horizon, sess, now), price, r.Loc)
	pj, _ := json.Marshal(payload)
	n := 0
	for _, u := range users {
		tag, err := r.Pool.Exec(ctx, `insert into alert_event (user_id, kind, severity, dedupe_key, message, payload, instrument_id, impact_id, status)
			values ($1, $2, 'normal', $3, $4, $5, $6, $7, 'queued') on conflict (user_id, dedupe_key) do nothing`,
			u, AlertKind, fmt.Sprintf("news_pick:%s:%d", now.Format("2006-01-02"), c.InstrumentID), msg, pj, c.InstrumentID, imp)
		if err != nil {
			return n, err
		}
		n += int(tag.RowsAffected())
	}
	return n, nil
}
