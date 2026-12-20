package alerts

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/db"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/telegram"
)

// Sender is the part of *telegram.Client the engine uses.
type Sender interface {
	SendLong(ctx context.Context, m telegram.OutMessage) ([]telegram.Message, error)
}

// Engine sends queued alert_event rows. It is the only code that sends alerts (docs/contracts.md §1).
type Engine struct {
	Q       *db.Queries
	Cfg     telegram.Config
	Sender  Sender // nil when TELEGRAM_BOT_TOKEN is empty → rows stay queued, job 'skipped'
	Loc     *time.Location
	Limiter *Limiter
	Batch   int // max events per tick (default 200)
	// Enrich (optional) adjusts a payload before formatting — the confidence score (ScoreEnricher) and
	// the recipient's What to do advice (AdviceEnricher).
	Enrich Enricher
	// Only, when non-empty, limits the run (queue expiry and sending) to these users' events. DB tests
	// set it so they never consume another user's queued alerts; production leaves it nil.
	Only []uuid.UUID
}

type RunStats struct {
	Sent     int `json:"sent"`
	Held     int `json:"held"`
	Digested int `json:"digested"`
	Muted    int `json:"muted"`
	Retried  int `json:"retried"`
	Failed   int `json:"failed"`
	Expired  int `json:"expired"`
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Run processes due queued events once (one /cron/tick).
func (e *Engine) Run(ctx context.Context, now time.Time) (int, *RunStats, error) {
	now = now.In(e.Loc)
	st := &RunStats{}
	var n int64
	var err error
	if len(e.Only) > 0 {
		n, err = e.Q.ExpireQueuedForUsers(ctx, db.ExpireQueuedForUsersParams{Before: ts(now.Add(-MaxQueueAge)), Users: e.Only})
	} else {
		n, err = e.Q.ExpireQueued(ctx, ts(now.Add(-MaxQueueAge)))
	}
	if err != nil {
		return 0, nil, err
	}
	st.Expired = int(n)
	if e.Sender == nil {
		return st.Expired, st, jobrun.Skip("TELEGRAM_BOT_TOKEN not set — alerts stay queued until it is (dropped to the brief after 24 h)")
	}
	batch := e.Batch
	if batch <= 0 {
		batch = 200
	}
	due, err := e.dueEvents(ctx, now, batch)
	if err != nil {
		return 0, nil, err
	}
	if len(due) == 0 {
		return st.Expired, st, nil
	}
	users := map[uuid.UUID]bool{}
	for _, ev := range due {
		users[ev.UserID] = true
	}
	ids := make([]uuid.UUID, 0, len(users))
	for u := range users {
		ids = append(ids, u)
	}
	chans, err := e.Q.ChannelsForUsers(ctx, ids)
	if err != nil {
		return 0, nil, err
	}
	settings := map[uuid.UUID]Settings{}
	for _, c := range chans {
		settings[c.UserID] = SettingsFrom(c)
	}
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, e.Loc)
	sentToday := map[uuid.UUID]int{}
	mutes := map[uuid.UUID]map[int64]bool{}
	lim := e.Limiter
	if lim == nil {
		lim = Shared
	}

	for _, ev := range due {
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) < 3*time.Second {
			break // finish inside the request; the rest go next tick
		}
		s, ok := settings[ev.UserID]
		if !ok {
			s = DefaultSettings()
		}
		if _, ok := sentToday[ev.UserID]; !ok {
			c, err := e.Q.SentSince(ctx, db.SentSinceParams{UserID: ev.UserID, Since: ts(dayStart)})
			if err != nil {
				return 0, nil, err
			}
			sentToday[ev.UserID] = int(c)
		}
		if _, ok := mutes[ev.UserID]; !ok {
			rows, err := e.Q.ActiveSymbolMutes(ctx, db.ActiveSymbolMutesParams{UserID: ev.UserID, Now: ts(now)})
			if err != nil {
				return 0, nil, err
			}
			m := map[int64]bool{}
			for _, r := range rows {
				m[r.InstrumentID] = true
			}
			mutes[ev.UserID] = m
		}
		symMuted := ev.InstrumentID != nil && mutes[ev.UserID][*ev.InstrumentID]
		linked := ev.TelegramChatID != nil
		d := Decide(EventInfo{Kind: ev.Kind, Severity: ev.Severity, CreatedAt: ev.CreatedAt.Time}, s, linked, symMuted, sentToday[ev.UserID], now)
		switch d.Action {
		case ActHold:
			if err := e.Q.HoldEvent(ctx, db.HoldEventParams{ID: ev.ID, NotBefore: ts(d.NotBefore), StatusReason: strp(d.Reason)}); err != nil {
				return 0, nil, err
			}
			st.Held++
			continue
		case ActDigest, ActMute:
			status := "digested"
			if d.Action == ActMute {
				status = "muted"
				st.Muted++
			} else {
				st.Digested++
			}
			if err := e.Q.SetEventStatus(ctx, db.SetEventStatusParams{ID: ev.ID, Status: status, StatusReason: strp(d.Reason)}); err != nil {
				return 0, nil, err
			}
			continue
		}

		chatID := *ev.TelegramChatID
		payload := ev.Payload
		if e.Enrich != nil {
			payload = e.Enrich(ctx, ev.UserID, ev.Kind, ev.ImpactID, ev.InstrumentID, payload)
		}
		text, markup := telegram.FormatAlertKind(e.Cfg, ev.Kind, ev.Severity, ev.Message, payload)
		if err := lim.Wait(ctx, chatID); err != nil {
			break
		}
		msgs, sendErr := e.Sender.SendLong(ctx, telegram.OutMessage{ChatID: chatID, Text: text, Markup: markup})
		uid := pgtype.UUID{Bytes: ev.UserID, Valid: true}
		evID := ev.ID
		if sendErr == nil {
			var pid *string
			if len(msgs) > 0 {
				s := strconv.FormatInt(msgs[len(msgs)-1].MessageID, 10)
				pid = &s
			}
			if err := e.Q.SetEventStatus(ctx, db.SetEventStatusParams{ID: ev.ID, Status: "sent", SentAt: ts(time.Now())}); err != nil {
				return 0, nil, err
			}
			_, _ = e.Q.LogMessage(ctx, db.LogMessageParams{UserID: uid, Kind: "alert", Status: "sent", ChatID: &chatID, AlertEventID: &evID, ProviderMessageID: pid})
			sentToday[ev.UserID]++
			st.Sent++
			continue
		}
		attempts := ev.Attempts + 1
		errText := sendErr.Error()
		p := db.EventSendFailedParams{ID: ev.ID, Attempts: attempts, LastError: &errText, Status: "queued"}
		if telegram.IsPermanent(sendErr) || int(attempts) >= MaxAttempts {
			p.Status, p.StatusReason = "failed", strp("send_failed")
			st.Failed++
		} else {
			wait := Backoff(int(attempts))
			if ra := telegram.RetryAfter(sendErr); ra > wait {
				wait = ra
			}
			p.NextAttemptAt = ts(now.Add(wait))
			p.StatusReason = strp("retry")
			st.Retried++
		}
		if err := e.Q.EventSendFailed(ctx, p); err != nil {
			return 0, nil, err
		}
		_, _ = e.Q.LogMessage(ctx, db.LogMessageParams{UserID: uid, Kind: "alert", Status: "failed", ChatID: &chatID, AlertEventID: &evID, Error: &errText})
	}
	return st.Sent, st, nil
}

func (e *Engine) dueEvents(ctx context.Context, now time.Time, batch int) ([]db.DueEventsRow, error) {
	if len(e.Only) == 0 {
		return e.Q.DueEvents(ctx, db.DueEventsParams{Now: ts(now), Lim: int32(batch)})
	}
	rows, err := e.Q.DueEventsForUsers(ctx, db.DueEventsForUsersParams{Now: ts(now), Lim: int32(batch), Users: e.Only})
	if err != nil {
		return nil, err
	}
	out := make([]db.DueEventsRow, len(rows))
	for i, r := range rows {
		out[i] = db.DueEventsRow(r)
	}
	return out, nil
}

// ---------- outbox helpers ----------

// Event is one outbox row to insert.
type Event struct {
	UserID       uuid.UUID
	RuleID       *int64
	Kind         string
	Severity     string
	DedupeKey    string
	Message      string
	Payload      telegram.Payload
	InstrumentID *int64
	SchemeCode   *int32
}

// Enqueue inserts an event (on conflict (user_id, dedupe_key) do nothing). Returns true when new.
func Enqueue(ctx context.Context, q *db.Queries, ev Event) (bool, error) {
	b, err := jsonMarshal(ev.Payload)
	if err != nil {
		return false, err
	}
	n, err := q.InsertEvent(ctx, db.InsertEventParams{UserID: ev.UserID, RuleID: ev.RuleID, Kind: ev.Kind, Severity: ev.Severity,
		DedupeKey: ev.DedupeKey, Message: ev.Message, Payload: b, InstrumentID: ev.InstrumentID, SchemeCode: ev.SchemeCode})
	return n > 0, err
}

// OutboxSender implements notify.Sender for the Phase 1 job-failure notifier: the message becomes a
// critical job_failure alert_event for the user whose Telegram is linked to TELEGRAM_ADMIN_CHAT_ID,
// so it goes through the engine (rate limits, logging). If that chat is not linked to any user it
// falls back to sending directly.
type OutboxSender struct {
	Q        *db.Queries
	Fallback interface {
		Send(ctx context.Context, chatID, text string) error
	}
	Now func() time.Time
}

func (o OutboxSender) Send(ctx context.Context, chatID, text string) error {
	id, err := strconv.ParseInt(chatID, 10, 64)
	if err == nil {
		u, uerr := o.Q.UserByChatID(ctx, &id)
		if uerr == nil {
			now := time.Now()
			if o.Now != nil {
				now = o.Now()
			}
			_, err := Enqueue(ctx, o.Q, Event{UserID: u.ID, Kind: KindJobFailure, Severity: "critical",
				DedupeKey: fmt.Sprintf("job_failure:%d", now.UnixNano()), Message: text})
			return err
		}
	}
	if o.Fallback == nil {
		return fmt.Errorf("admin chat %s is not linked to a user and no fallback sender", chatID)
	}
	return o.Fallback.Send(ctx, chatID, text)
}
