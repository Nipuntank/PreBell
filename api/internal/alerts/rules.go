// Package alerts is the Phase 3 alert engine (PROJECT_SCOPE.md §19): rule defaults, evaluators that
// INSERT into the alert_event outbox, and the sender that applies settings, quiet hours, mute, daily
// cap, digest routing and rate limits before sending on Telegram.
package alerts

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/db"
)

// Alert kinds (alert_event.kind / alert_rule.kind).
const (
	KindPriceMove     = "price_move"     // holding day move
	KindStarredMove   = "starred_move"   // starred (not held) day move
	KindTargetPrice   = "target_price"   // star target / custom target rule
	KindWeek52        = "week52"         // 52-week high / low on a holding or star
	KindPortfolioMove = "portfolio_move" // whole portfolio day move
	KindNavDrop       = "nav_drop"       // MF NAV day drop
	KindMetalMove     = "metal_move"     // gold / silver day move
	KindJobFailure    = "job_failure"    // admin only
	KindMute          = "mute"           // alert_rule only: per-symbol mute {"until": ts}
)

// DefaultRule is one per-user default (alert_rule with instrument_id/scheme_code null).
type DefaultRule struct {
	Kind     string
	Params   map[string]float64
	Severity string
}

// Defaults are §19 "Default rules (editable per user)".
var Defaults = []DefaultRule{
	{KindPriceMove, map[string]float64{"normal": 3, "critical": 5}, "normal"},
	{KindStarredMove, map[string]float64{"pct": 5}, "normal"},
	{KindPortfolioMove, map[string]float64{"pct": 2}, "normal"},
	{KindNavDrop, map[string]float64{"pct": 2}, "normal"},
	{KindMetalMove, map[string]float64{"pct": 1.5}, "normal"},
	{KindTargetPrice, map[string]float64{}, "critical"},
	{KindWeek52, map[string]float64{}, "digest"},
}

var ensured sync.Map // uuid → true: defaults already ensured by this process

// EnsureDefaults creates the telegram notification_channel row and any missing default rule
// (lazily: on link, first settings read, or first evaluator run that sees the user).
func EnsureDefaults(ctx context.Context, q *db.Queries, userID uuid.UUID) error {
	if _, ok := ensured.Load(userID); ok {
		return nil
	}
	if err := q.EnsureChannel(ctx, userID); err != nil {
		return err
	}
	for _, d := range Defaults {
		b, _ := json.Marshal(d.Params)
		if err := q.InsertDefaultRule(ctx, db.InsertDefaultRuleParams{UserID: userID, Kind: d.Kind, Params: b, Severity: d.Severity}); err != nil {
			return err
		}
	}
	ensured.Store(userID, true)
	return nil
}

// ForgetEnsured clears the cache (tests).
func ForgetEnsured() { ensured = sync.Map{} }

// Rule is a parsed alert_rule.
type Rule struct {
	ID           int64
	Kind         string
	InstrumentID *int64
	SchemeCode   *int32
	Params       map[string]any
	Severity     string
	Active       bool
}

func (r Rule) Num(k string, def float64) float64 {
	switch v := r.Params[k].(type) {
	case float64:
		return v
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func (r Rule) Str(k string) string {
	s, _ := r.Params[k].(string)
	return s
}

// UserRules groups one user's active rules.
type UserRules struct {
	Default    map[string]Rule  // kind → default rule (only if active)
	Targets    map[int64][]Rule // instrument → custom target_price rules
	MoveByInst map[int64]Rule   // instrument → custom price_move override
}

func GroupRules(rows []db.RulesForUsersRow) map[uuid.UUID]*UserRules {
	out := map[uuid.UUID]*UserRules{}
	for _, r := range rows {
		ur := out[r.UserID]
		if ur == nil {
			ur = &UserRules{Default: map[string]Rule{}, Targets: map[int64][]Rule{}, MoveByInst: map[int64]Rule{}}
			out[r.UserID] = ur
		}
		rule := Rule{ID: r.ID, Kind: r.Kind, InstrumentID: r.InstrumentID, SchemeCode: r.SchemeCode, Severity: r.Severity, Active: r.Active}
		_ = json.Unmarshal(r.Params, &rule.Params)
		if rule.Params == nil {
			rule.Params = map[string]any{}
		}
		switch {
		case r.InstrumentID == nil && r.SchemeCode == nil:
			ur.Default[r.Kind] = rule
		case r.Kind == KindTargetPrice && r.InstrumentID != nil:
			ur.Targets[*r.InstrumentID] = append(ur.Targets[*r.InstrumentID], rule)
		case r.Kind == KindPriceMove && r.InstrumentID != nil:
			ur.MoveByInst[*r.InstrumentID] = rule
		}
	}
	return out
}

// ---------- channel settings ----------

// Settings is notification_channel (telegram) as the engine uses it. Times are minutes after midnight IST.
type Settings struct {
	Enabled         bool
	QuietFrom       int
	QuietTo         int
	DailyCap        int
	MutedUntil      *time.Time
	CriticalInQuiet bool
	MorningBrief    bool
	EveningBrief    bool
	Routing         map[string]string // kind → instant | brief | off
}

func DefaultSettings() Settings {
	return Settings{Enabled: true, QuietFrom: 22*60 + 30, QuietTo: 7*60 + 30, DailyCap: 20, CriticalInQuiet: true,
		MorningBrief: true, EveningBrief: true, Routing: map[string]string{}}
}

func SettingsFrom(c db.NotificationChannel) Settings {
	s := Settings{Enabled: c.Enabled, QuietFrom: TimeToMin(c.QuietFrom), QuietTo: TimeToMin(c.QuietTo), DailyCap: int(c.DailyCap),
		CriticalInQuiet: c.CriticalInQuiet, MorningBrief: c.MorningBrief, EveningBrief: c.EveningBrief, Routing: map[string]string{}}
	if c.MutedUntil.Valid {
		t := c.MutedUntil.Time
		s.MutedUntil = &t
	}
	_ = json.Unmarshal(c.Routing, &s.Routing)
	if s.Routing == nil {
		s.Routing = map[string]string{}
	}
	return s
}

func TimeToMin(t pgtype.Time) int {
	if !t.Valid {
		return 0
	}
	return int(t.Microseconds / 60e6)
}

func MinToTime(m int) pgtype.Time {
	return pgtype.Time{Microseconds: int64(m) * 60e6, Valid: true}
}
