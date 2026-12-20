package premarket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/db"
	"prebell/api/internal/impact"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/llm"
	"prebell/api/internal/telegram"
)

// Schedule (IST, trading days). Generation is tried from 08:40 until the open, at most MaxAttempts
// times a day; the Telegram message is queued with not_before = 08:45.
const (
	StartMin    = 8*60 + 40
	EndMin      = 9*60 + 15
	SendMin     = 8*60 + 45
	MaxAttempts = 3
)

// AlertKind is alert_event.kind for the outlook message.
const AlertKind = "premarket"

// Model and cost knobs: one Sonnet call per trading day, low effort, ~2k output tokens max.
const (
	Model     = llm.ModelChat
	MaxTokens = 2000
)

// Completer is the slice of *llm.Client the job uses (tests pass a client pointed at a fake server).
type Completer interface {
	DoJSON(ctx context.Context, call llm.Call, out any) (llm.Result, error)
}

// Job generates today's outlook, stores it with every user's portfolio note and queues the messages.
type Job struct {
	Pool *pgxpool.Pool
	Q    *db.Queries
	Cal  TradingDays
	Loc  *time.Location
	AI   Completer // nil = AI not configured → job skipped
	Now  func() time.Time
}

type Stats struct {
	TradeDate string  `json:"trade_date"`
	Status    string  `json:"status"` // generated | already_done | skipped | failed
	Model     string  `json:"model,omitempty"`
	CostUSD   float64 `json:"cost_usd,omitempty"`
	Stocks    int     `json:"stocks,omitempty"`
	Users     int     `json:"users_with_note,omitempty"`
	Queued    int     `json:"messages_queued,omitempty"`
	NewsItems int     `json:"news_items_in_pack,omitempty"`
}

func (j *Job) now() time.Time {
	if j.Now != nil {
		return j.Now().In(j.Loc)
	}
	return time.Now().In(j.Loc)
}

// Due: trading day, 08:40 ≤ now < 09:15, and today's outlook is neither done nor out of attempts.
func Due(ctx context.Context, pool *pgxpool.Pool, cal TradingDays, now time.Time) (bool, error) {
	m := now.Hour()*60 + now.Minute()
	if m < StartMin || m >= EndMin {
		return false, nil
	}
	ok, err := cal.IsTradingDay(ctx, now)
	if err != nil || !ok {
		return false, err
	}
	var status string
	var attempts int
	err = pool.QueryRow(ctx, `select status, attempts from market_outlook where trade_date = $1::date`, now.Format("2006-01-02")).Scan(&status, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return status != "ok" && attempts < MaxAttempts, nil
}

// Run is one attempt. Without AI it returns jobrun.Skip (status 'skipped', nothing stored).
func (j *Job) Run(ctx context.Context) (Stats, error) {
	now := j.now()
	st := Stats{TradeDate: now.Format("2006-01-02")}
	if j.AI == nil {
		st.Status = "skipped"
		return st, jobrun.Skip("pre-market outlook skipped: AI not configured (no model API key)")
	}
	pack, err := (&Builder{Pool: j.Pool, Q: j.Q, Cal: j.Cal, Loc: j.Loc}).Build(ctx, now)
	if err != nil {
		return st, err
	}
	st.NewsItems = len(pack.News)
	if len(pack.Indices) == 0 && len(pack.Global) == 0 {
		st.Status = "skipped"
		return st, jobrun.Skip("pre-market outlook skipped: no index or global data yet")
	}
	packJSON, _ := json.Marshal(pack)

	o, res, err := Generate(ctx, j.AI, pack)
	st.Model, st.CostUSD = Model, res.CostUSD
	if err != nil {
		st.Status = "failed"
		_, _ = j.Pool.Exec(ctx, `insert into market_outlook (trade_date, status, attempts, data_pack, model, error)
			values ($1::date, 'failed', 1, $2, $3, $4)
			on conflict (trade_date) do update set attempts = market_outlook.attempts + 1, error = excluded.error,
			  data_pack = excluded.data_pack, updated_at = now() where market_outlook.status <> 'ok'`,
			st.TradeDate, packJSON, Model, clip(err.Error(), 500))
		return st, fmt.Errorf("pre-market outlook: %w", err)
	}
	ScoreIdeas(ctx, j.Pool, &o)
	content, _ := json.Marshal(o)
	var id int64
	err = j.Pool.QueryRow(ctx, `insert into market_outlook (trade_date, status, attempts, content, data_pack, model)
		values ($1::date, 'ok', 1, $2, $3, $4)
		on conflict (trade_date) do update set status = 'ok', attempts = market_outlook.attempts + 1, content = excluded.content,
		  data_pack = excluded.data_pack, model = excluded.model, error = null, updated_at = now()
		returning id`, st.TradeDate, content, packJSON, Model).Scan(&id)
	if err != nil {
		return st, err
	}
	st.Status, st.Stocks = "generated", len(o.Stocks)
	users, queued, err := j.deliver(ctx, id, &o, now)
	st.Users, st.Queued = users, queued
	return st, err
}

// Generate makes the one model call for a pack and validates the answer against it (no DB).
func Generate(ctx context.Context, ai Completer, pack *Pack) (Outlook, llm.Result, error) {
	if ai == nil {
		return Outlook{}, llm.Result{}, llm.ErrNotConfigured
	}
	var raw json.RawMessage
	res, err := ai.DoJSON(ctx, llm.Call{Purpose: "premarket", Model: Model, System: SystemPrompt, User: UserPrompt(pack),
		MaxTokens: MaxTokens, Effort: "low"}, &raw)
	if err != nil {
		return Outlook{}, res, err
	}
	m, err := Parse(string(raw))
	if err != nil {
		return Outlook{}, res, err
	}
	o, err := Finalize(m, pack)
	return o, res, err
}

// deliver (routing, quiet hours and caps are applied later by the Phase 3 engine) stores each user's portfolio note and queues one Telegram message per linked user who wants it.
func (j *Job) deliver(ctx context.Context, outlookID int64, o *Outlook, now time.Time) (int, int, error) {
	rows, err := j.Pool.Query(ctx, `select distinct h.user_id from holding h join app_user u on u.id = h.user_id
		where u.is_active and h.instrument_id is not null and h.qty > 0`)
	if err != nil {
		return 0, 0, err
	}
	holders, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, 0, err
	}
	notes := map[uuid.UUID]*PortfolioNote{}
	for _, u := range holders {
		ex, err := j.Q.UserStockExposure(ctx, u)
		if err != nil {
			return 0, 0, err
		}
		n := BuildPortfolioNote(o, ExposureFromRows(ex))
		if n == nil {
			continue
		}
		b, _ := json.Marshal(n)
		if _, err := j.Pool.Exec(ctx, `insert into market_outlook_user (outlook_id, user_id, content) values ($1, $2, $3)
			on conflict (outlook_id, user_id) do update set content = excluded.content, created_at = now()`, outlookID, u, b); err != nil {
			return 0, 0, err
		}
		notes[u] = n
	}

	linked, err := j.Q.LinkedUsers(ctx)
	if err != nil {
		return len(notes), 0, err
	}
	ids := make([]uuid.UUID, len(linked))
	for i, u := range linked {
		ids[i] = u.ID
	}
	chans, err := j.Q.ChannelsForUsers(ctx, ids)
	if err != nil {
		return len(notes), 0, err
	}
	want := map[uuid.UUID]bool{}
	for _, c := range chans {
		want[c.UserID] = c.Enabled && c.Premarket
	}
	notBefore := time.Date(now.Year(), now.Month(), now.Day(), SendMin/60, SendMin%60, 0, 0, j.Loc)
	queued := 0
	for _, u := range linked {
		if w, ok := want[u.ID]; ok && !w {
			continue // no row = defaults (on)
		}
		html := RenderTelegram(o, notes[u.ID])
		title := PlainTitle(o)
		payload := telegram.Payload{Title: title, Lines: o.Drivers, HTML: html,
			Buttons: []telegram.Button{{Text: "Open dashboard", Action: "url:/dashboard"}}}
		pj, _ := json.Marshal(payload)
		tag, err := j.Pool.Exec(ctx, `insert into alert_event (user_id, kind, severity, dedupe_key, message, payload, status, not_before)
			values ($1, $2, 'normal', $3, $4, $5, 'queued', $6) on conflict (user_id, dedupe_key) do nothing`,
			u.ID, AlertKind, "premarket:"+o.TradeDate, telegram.StripTags(html), pj, notBefore)
		if err != nil {
			return len(notes), queued, err
		}
		queued += int(tag.RowsAffected())
	}
	return len(notes), queued, nil
}

// ScoreIdeas sets each stock idea's confidence score (impact.ConfidenceScore, kind "idea"): the call's
// direction, the AI's confidence on the linked story's impact analysis when there is one, and the same
// source / corroboration / signal / score / track-record inputs as a news impact. Errors skip the idea.
func ScoreIdeas(ctx context.Context, pool *pgxpool.Pool, o *Outlook) {
	for i := range o.Stocks {
		st := &o.Stocks[i]
		var iid int64
		if err := pool.QueryRow(ctx, `select id from instrument where nse_symbol = $1 order by is_active desc limit 1`, st.Symbol).Scan(&iid); err != nil {
			continue
		}
		r := impact.ScoreRef{Kind: impact.ScoreIdea, InstrumentID: iid, Direction: impact.CallDirection(st.Call), PublishedAt: time.Now()}
		if st.NewsID != 0 && (st.NewsKind == "news" || st.NewsKind == "filing") {
			r.ItemKind, r.ItemID = st.NewsKind, st.NewsID
			col := "news_id"
			if st.NewsKind == "filing" {
				col = "filing_id"
			}
			var ev *string
			var pub *time.Time
			_ = pool.QueryRow(ctx, `select id, confidence, event_type, coalesce(published_at, created_at) from news_impact
				where `+col+` = $1 and instrument_id = $2`, st.NewsID, iid).Scan(&r.ImpactID, &r.AIConfidence, &ev, &pub)
			if ev != nil {
				r.EventType = *ev
			}
			if pub != nil {
				r.PublishedAt = *pub
			}
		}
		in, err := impact.LoadScoreInputs(ctx, pool, r)
		if err != nil {
			slog.Warn("premarket idea score failed", "symbol", st.Symbol, "err", err)
			continue
		}
		sc := impact.ConfidenceScore(in)
		st.Score, st.ScoreWhy = sc.Value, sc.Why
	}
}
