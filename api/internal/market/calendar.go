// Package market holds trading-calendar helpers (and, in Phase 1, Angel One quotes).
package market

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/db"
)

// NSE equity regular session (IST).
var (
	OpenHour, OpenMin   = 9, 15
	CloseHour, CloseMin = 15, 30
)

// HolidayStore is the slice of *db.Queries the calendar needs (an interface so tests can fake it).
type HolidayStore interface {
	IsSpecialSession(ctx context.Context, day pgtype.Date) (bool, error)
	CountHolidayOn(ctx context.Context, day pgtype.Date) (int64, error)
	HolidaysBetween(ctx context.Context, arg db.HolidaysBetweenParams) ([]db.HolidaysBetweenRow, error)
}

type Calendar struct {
	q   HolidayStore
	loc *time.Location
}

func NewCalendar(q HolidayStore, loc *time.Location) *Calendar { return &Calendar{q: q, loc: loc} }

// Location is the exchange time zone (Asia/Kolkata).
func (c *Calendar) Location() *time.Location { return c.loc }

// IsTradingDay: Mon–Fri and not an NSE equity holiday; special sessions (e.g. Muhurat) count as trading.
func (c *Calendar) IsTradingDay(ctx context.Context, t time.Time) (bool, error) {
	d := t.In(c.loc)
	day := pgtype.Date{Time: time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
	if special, err := c.q.IsSpecialSession(ctx, day); err != nil {
		return false, err
	} else if special {
		return true, nil
	}
	if wd := d.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return false, nil
	}
	n, err := c.q.CountHolidayOn(ctx, day)
	if err != nil {
		return false, err
	}
	return n == 0, nil
}

// IsMarketOpen: trading day and inside 09:15–15:30 IST.
func (c *Calendar) IsMarketOpen(ctx context.Context, t time.Time) (bool, error) {
	ok, err := c.IsTradingDay(ctx, t)
	if err != nil || !ok {
		return false, err
	}
	d := t.In(c.loc)
	mins := d.Hour()*60 + d.Minute()
	return mins >= OpenHour*60+OpenMin && mins < CloseHour*60+CloseMin, nil
}
