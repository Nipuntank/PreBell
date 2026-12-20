// Package impact turns a stored news item / filing that touches a held or starred instrument into
// (1) an optional AI impact analysis (§11.2 JSON, once per news × company, shared by all users) and
// (2) alert_event outbox rows + morning brief items for every holder / starrer (Phase 3 sends).
//
// Without ANTHROPIC_API_KEY step (1) is skipped; step (2) still runs with code-only content.
package impact

import (
	"context"
	"time"
)

// TradingDays answers "is this date an NSE trading day" (market.Calendar satisfies it).
type TradingDays interface {
	IsTradingDay(ctx context.Context, t time.Time) (bool, error)
}

// Market hours (IST).
const (
	openMin  = 9*60 + 15
	closeMin = 15*60 + 30
)

// Session describes when news lands relative to the market (§11.3).
type Session struct {
	DuringMarket bool      // published on a trading day between 09:15 and 15:30 IST
	Horizon      string    // default horizon: "today" during market hours, else "next_session"
	NextSession  time.Time // the session whose price reaction we measure (date, IST midnight)
	Overnight    bool      // after 15:30 / before 08:30 / holiday → goes into the morning brief
}

// SessionFor applies the timing rules: market hours → today (show the move so far);
// after 15:30, before the open, on weekends/holidays → next session.
func SessionFor(ctx context.Context, cal TradingDays, published time.Time, loc *time.Location) (Session, error) {
	t := published.In(loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	trading, err := cal.IsTradingDay(ctx, day)
	if err != nil {
		return Session{}, err
	}
	m := t.Hour()*60 + t.Minute()
	s := Session{}
	switch {
	case trading && m >= openMin && m < closeMin:
		s.DuringMarket, s.Horizon, s.NextSession = true, "today", day
	case trading && m < openMin:
		s.Horizon, s.NextSession = "next_session", day
	default:
		s.Horizon = "next_session"
		next, err := nextTradingDay(ctx, cal, day.AddDate(0, 0, 1))
		if err != nil {
			return Session{}, err
		}
		s.NextSession = next
	}
	s.Overnight = !s.DuringMarket && !(trading && m >= closeMin && m < 16*60) // 15:30–16:00 goes in the evening wrap
	if trading && m >= 8*60+30 && m < openMin {
		s.Overnight = false // after the morning brief went out: alert only
	}
	return s, nil
}

func nextTradingDay(ctx context.Context, cal TradingDays, from time.Time) (time.Time, error) {
	d := from
	for i := 0; i < 15; i++ {
		ok, err := cal.IsTradingDay(ctx, d)
		if err != nil {
			return time.Time{}, err
		}
		if ok {
			return d, nil
		}
		d = d.AddDate(0, 0, 1)
	}
	return d, nil
}

// CoerceHorizon keeps the AI's horizon consistent with the clock: "today" is impossible when the
// market is closed, and the timing rule's horizon replaces an empty value.
func CoerceHorizon(ai string, s Session) string {
	switch ai {
	case "weeks", "long_term":
		return ai
	case "today":
		if s.DuringMarket {
			return "today"
		}
		return "next_session"
	case "next_session":
		return "next_session"
	}
	return s.Horizon
}
