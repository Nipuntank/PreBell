// Package audit reads the Activity log. Rows are written by Postgres triggers (migration
// 20261204007200_audit_log.sql), so nothing here writes: every change on the audited tables lands in
// audit_log whichever path made it (web, Telegram bot, broker sync, imports, jobs).
//
// A writer that knows where a change comes from can tag it inside its DB transaction:
//
//	select set_config('app.audit_source', 'telegram', true)  -- web | telegram | broker_sync | import | job
//
// Untagged rows get a source inferred in the same transaction (broker/csv/cas/SIP transaction rows, an
// import commit) or none.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/db"
)

// DefaultLimit and MaxLimit bound one page of GET /api/audit.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// Entities are the values of audit_log.entity (the ?entity= filter accepts only these).
var Entities = []string{
	"account", "holding", "transaction", "asset", "import", "review_item", "alert_rule",
	"notification_settings", "ai_prefs", "telegram_link", "profile", "broker_connection", "report",
	"target_allocation", "saved_screen",
}

// Actions are the values of audit_log.action.
var Actions = []string{"create", "update", "delete"}

// Item is one Activity log entry on the wire.
type Item struct {
	ID       int64           `json:"id"`
	At       time.Time       `json:"at"`
	Entity   string          `json:"entity"`
	EntityID *string         `json:"entityId"`
	Action   string          `json:"action"`
	Source   *string         `json:"source"`
	Summary  string          `json:"summary"`
	Changes  json.RawMessage `json:"changes"`
	// TxID is the DB transaction that wrote the row: the web groups bulk changes (an import commit,
	// an account delete and its cascade) by it. Null on backfilled import history.
	TxID *int64 `json:"txId"`
}

// Page is the GET /api/audit response. NextCursor is the ?before= of the next page, null on the last one.
type Page struct {
	Items      []Item  `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// BadRequestError is a filter the API answers with 400 {"error": Msg}.
type BadRequestError struct{ Msg string }

func (e *BadRequestError) Error() string { return e.Msg }

// IsBadRequest reports whether err is a *BadRequestError.
func IsBadRequest(err error) bool {
	var b *BadRequestError
	return errors.As(err, &b)
}

func bad(msg string) error { return &BadRequestError{Msg: msg} }

// ParseQuery turns ?entity=&action=&from=&to=&q=&limit=&before= into query params for user.
// from / to are YYYY-MM-DD days in loc, both inclusive.
func ParseQuery(v url.Values, user uuid.UUID, loc *time.Location) (db.ListAuditParams, error) {
	p := db.ListAuditParams{UserID: user, RowLimit: DefaultLimit}
	if e := strings.TrimSpace(v.Get("entity")); e != "" {
		if !contains(Entities, e) {
			return p, bad("unknown entity: " + e)
		}
		p.Entity = &e
	}
	if a := strings.TrimSpace(v.Get("action")); a != "" {
		if !contains(Actions, a) {
			return p, bad("unknown action: " + a)
		}
		p.Action = &a
	}
	var from, to time.Time
	if s := v.Get("from"); s != "" {
		d, err := time.ParseInLocation("2006-01-02", s, loc)
		if err != nil {
			return p, bad("from must be YYYY-MM-DD")
		}
		from = d
		p.FromAt = pgtype.Timestamptz{Time: d, Valid: true}
	}
	if s := v.Get("to"); s != "" {
		d, err := time.ParseInLocation("2006-01-02", s, loc)
		if err != nil {
			return p, bad("to must be YYYY-MM-DD")
		}
		to = d
		p.ToAt = pgtype.Timestamptz{Time: d.AddDate(0, 0, 1), Valid: true} // inclusive day
	}
	if !from.IsZero() && !to.IsZero() && to.Before(from) {
		return p, bad("to is before from")
	}
	if q := strings.TrimSpace(v.Get("q")); q != "" {
		if len(q) > 100 {
			q = q[:100]
		}
		q = likeEscape(q)
		p.Q = &q
	}
	if s := v.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return p, bad("limit must be a positive number")
		}
		p.RowLimit = int32(min(n, MaxLimit))
	}
	if s := v.Get("before"); s != "" {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id < 1 {
			return p, bad("before must be a cursor from nextCursor")
		}
		p.BeforeID = &id
	}
	return p, nil
}

// List loads one page (fetching one row more than asked to know whether a next page exists).
func List(ctx context.Context, q *db.Queries, p db.ListAuditParams) (Page, error) {
	want := p.RowLimit
	p.RowLimit = want + 1
	rows, err := q.ListAudit(ctx, p)
	if err != nil {
		return Page{}, err
	}
	out := Page{Items: make([]Item, 0, min(len(rows), int(want)))}
	for i, r := range rows {
		if int32(i) == want {
			c := strconv.FormatInt(out.Items[len(out.Items)-1].ID, 10)
			out.NextCursor = &c
			break
		}
		ch := json.RawMessage(r.Changes)
		if len(ch) == 0 {
			ch = json.RawMessage("{}")
		}
		out.Items = append(out.Items, Item{
			ID: r.ID, At: r.At.Time, Entity: r.Entity, EntityID: r.EntityID, Action: r.Action,
			Source: r.Source, Summary: r.Summary, Changes: ch, TxID: r.TxID,
		})
	}
	return out, nil
}

// likeEscape makes q literal inside ILIKE '%' || q || '%' (backslash is the default escape).
func likeEscape(q string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
