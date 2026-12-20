package market

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/db"
)

// Pre-open session (order entry) before the 09:15 open.
var PreOpenHour, PreOpenMin = 9, 0

// HolidayInfo is one NSE equity calendar entry. Special = a special session on that day (e.g. Muhurat),
// i.e. the market is OPEN even if it is a weekend.
type HolidayInfo struct {
	Description string
	Special     bool
}

// Holidays maps "YYYY-MM-DD" (IST calendar date) → entry.
type Holidays map[string]HolidayInfo

type NextHoliday struct {
	Date        string `json:"date"`
	Description string `json:"description"`
	DaysAway    int    `json:"daysAway"`
}

// Status is the market state shown on the dashboard.
type Status struct {
	State       string       `json:"state"` // open | pre_open | closed | holiday | weekend
	Label       string       `json:"label"`
	Now         time.Time    `json:"now"`
	TradingDay  bool         `json:"tradingDay"`
	HolidayName string       `json:"holidayName,omitempty"`
	ClosesAt    *time.Time   `json:"closesAt,omitempty"`
	NextOpen    time.Time    `json:"nextOpen"`
	NextHoliday *NextHoliday `json:"nextHoliday,omitempty"`
}

func dayKey(t time.Time) string { return t.Format("2006-01-02") }

// IsTradingDate is the pure version of Calendar.IsTradingDay.
func IsTradingDate(d time.Time, hol Holidays) bool {
	if h, ok := hol[dayKey(d)]; ok {
		return h.Special
	}
	wd := d.Weekday()
	return wd != time.Saturday && wd != time.Sunday
}

func at(d time.Time, hh, mm int) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, d.Location())
}

// ComputeStatus derives the market state at now (any zone; converted to loc) from the holiday map.
// hol must cover today .. at least the next couple of weeks for NextOpen, and ~a year for NextHoliday.
func ComputeStatus(now time.Time, loc *time.Location, hol Holidays) Status {
	now = now.In(loc)
	s := Status{Now: now, TradingDay: IsTradingDate(now, hol)}
	open, closeT, preOpen := at(now, OpenHour, OpenMin), at(now, CloseHour, CloseMin), at(now, PreOpenHour, PreOpenMin)

	switch {
	case !s.TradingDay:
		if h, ok := hol[dayKey(now)]; ok && !h.Special {
			s.State, s.HolidayName = "holiday", h.Description
			s.Label = "Market holiday: " + h.Description
		} else {
			s.State, s.Label = "weekend", "Closed for the weekend"
		}
	case now.Before(preOpen):
		s.State, s.Label = "closed", "Opens at 9:15 am"
	case now.Before(open):
		s.State, s.Label = "pre_open", "Pre-open session"
	case now.Before(closeT):
		s.State, s.Label = "open", "Market open"
		c := closeT
		s.ClosesAt = &c
	default:
		s.State, s.Label = "closed", "Market closed"
	}

	// Next session open: today if still ahead, else the next trading date (look ahead up to 30 days).
	if s.TradingDay && now.Before(open) {
		s.NextOpen = open
	} else {
		d := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		for i := 1; i <= 30; i++ {
			nd := d.AddDate(0, 0, i)
			if IsTradingDate(nd, hol) {
				s.NextOpen = at(nd, OpenHour, OpenMin)
				break
			}
		}
	}

	// Next (non-special) holiday strictly after today that falls on a weekday — weekend holidays
	// don't close the market any extra day, so they are not "upcoming holidays" for the user.
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	var best *NextHoliday
	for k, h := range hol {
		if h.Special {
			continue
		}
		d, err := time.ParseInLocation("2006-01-02", k, loc)
		if err != nil || !d.After(today) || d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		days := int(d.Sub(today).Hours()/24 + 0.5)
		if best == nil || days < best.DaysAway {
			best = &NextHoliday{Date: k, Description: h.Description, DaysAway: days}
		}
	}
	s.NextHoliday = best
	return s
}

// LoadHolidays reads NSE equity holidays in [from, to] (IST dates).
func (c *Calendar) LoadHolidays(ctx context.Context, from, to time.Time) (Holidays, error) {
	rows, err := c.q.HolidaysBetween(ctx, db.HolidaysBetweenParams{
		FromDate: pgDate(from.In(c.loc)), ToDate: pgDate(to.In(c.loc)),
	})
	if err != nil {
		return nil, err
	}
	out := make(Holidays, len(rows))
	for _, r := range rows {
		out[r.HolidayDate.Time.Format("2006-01-02")] = HolidayInfo{Description: r.Description, Special: r.IsSpecialSession}
	}
	return out, nil
}

// Status is the DB-backed market status at now.
func (c *Calendar) Status(ctx context.Context, now time.Time) (Status, error) {
	n := now.In(c.loc)
	hol, err := c.LoadHolidays(ctx, n.AddDate(0, 0, -1), n.AddDate(1, 0, 0))
	if err != nil {
		return Status{}, err
	}
	return ComputeStatus(now, c.loc, hol), nil
}

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}
