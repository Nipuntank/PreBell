package market

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/db"
)

var ist = func() *time.Location {
	l, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		panic(err)
	}
	return l
}()

// 2026 NSE equity holidays used by the tests (subset of the real list) + a Sunday special session.
var testHolidays = Holidays{
	"2026-01-26": {Description: "Republic Day"},
	"2026-03-03": {Description: "Holi"},
	"2026-04-03": {Description: "Good Friday"},
	"2026-08-15": {Description: "Independence Day"},               // Saturday
	"2026-11-08": {Description: "Muhurat trading", Special: true}, // Sunday, special session
	"2026-11-10": {Description: "Diwali-Balipratipada"},
	"2026-12-25": {Description: "Christmas"},
}

func ts(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, ist)
	if err != nil {
		panic(err)
	}
	return t
}

func TestComputeStatus(t *testing.T) {
	cases := []struct {
		name, now, state, nextOpen string
	}{
		{"weekday before pre-open", "2026-12-01 08:59", "closed", "2026-12-01 09:15"},
		{"pre-open starts 09:00", "2026-12-01 09:00", "pre_open", "2026-12-01 09:15"},
		{"open at exactly 09:15", "2026-12-01 09:15", "open", "2026-12-02 09:15"},
		{"still open 15:29", "2026-12-01 15:29", "open", "2026-12-02 09:15"},
		{"closed at exactly 15:30", "2026-12-01 15:30", "closed", "2026-12-02 09:15"},
		{"friday evening -> monday", "2026-11-27 18:00", "closed", "2026-11-30 09:15"},
		{"saturday", "2026-11-28 10:00", "weekend", "2026-11-30 09:15"},
		{"holiday on weekday", "2026-03-03 10:00", "holiday", "2026-03-04 09:15"},
		{"good friday -> skips weekend", "2026-04-03 11:00", "holiday", "2026-04-06 09:15"},
		{"thursday before christmas friday -> monday", "2026-12-24 16:00", "closed", "2026-12-28 09:15"},
		{"weekend holiday still weekend-closed", "2026-08-15 10:00", "holiday", "2026-08-17 09:15"},
		{"special session on sunday is a trading day", "2026-11-08 10:00", "open", "2026-11-09 09:15"},
		{"saturday before special sunday -> sunday", "2026-11-07 10:00", "weekend", "2026-11-08 09:15"},
		{"monday after special sunday, holiday tuesday", "2026-11-09 16:00", "closed", "2026-11-11 09:15"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := ComputeStatus(ts(c.now), ist, testHolidays)
			if s.State != c.state {
				t.Errorf("state = %q, want %q (label %q)", s.State, c.state, s.Label)
			}
			if got := s.NextOpen.Format("2006-01-02 15:04"); got != c.nextOpen {
				t.Errorf("nextOpen = %s, want %s", got, c.nextOpen)
			}
		})
	}
}

func TestComputeStatusConvertsFromUTC(t *testing.T) {
	// 03:50 UTC = 09:20 IST → open; 10:00 UTC = 15:30 IST → closed.
	if s := ComputeStatus(time.Date(2026, 12, 1, 3, 50, 0, 0, time.UTC), ist, testHolidays); s.State != "open" {
		t.Fatalf("03:50 UTC: got %s, want open", s.State)
	}
	if s := ComputeStatus(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), ist, testHolidays); s.State != "closed" {
		t.Fatalf("10:00 UTC: got %s, want closed", s.State)
	}
	// 20:00 UTC on Thu 24 Dec is already Friday 25 Dec 01:30 IST (Christmas).
	s := ComputeStatus(time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC), ist, testHolidays)
	if s.State != "holiday" || s.HolidayName != "Christmas" {
		t.Fatalf("got %s %q, want holiday Christmas", s.State, s.HolidayName)
	}
}

func TestNextHoliday(t *testing.T) {
	s := ComputeStatus(ts("2026-12-01 10:00"), ist, testHolidays)
	if s.NextHoliday == nil || s.NextHoliday.Date != "2026-12-25" || s.NextHoliday.DaysAway != 24 {
		t.Fatalf("next holiday = %+v, want 2026-12-25 in 24 days", s.NextHoliday)
	}
	// From 1 Aug: Independence Day falls on a Saturday → skipped; special sessions never count.
	s = ComputeStatus(ts("2026-08-01 10:00"), ist, testHolidays)
	if s.NextHoliday == nil || s.NextHoliday.Date != "2026-11-10" {
		t.Fatalf("next holiday = %+v, want 2026-11-10", s.NextHoliday)
	}
	// Today's own holiday is not "next".
	s = ComputeStatus(ts("2026-12-25 10:00"), ist, testHolidays)
	if s.NextHoliday != nil {
		t.Fatalf("want no next holiday after Christmas in test data, got %+v", s.NextHoliday)
	}
	if s.ClosesAt != nil {
		t.Fatal("closesAt must be nil when closed")
	}
}

// fakeStore implements HolidayStore from a Holidays map (exercises the DB-backed Calendar methods).
type fakeStore struct{ h Holidays }

func (f fakeStore) IsSpecialSession(_ context.Context, d pgtype.Date) (bool, error) {
	h, ok := f.h[d.Time.Format("2006-01-02")]
	return ok && h.Special, nil
}

func (f fakeStore) CountHolidayOn(_ context.Context, d pgtype.Date) (int64, error) {
	if h, ok := f.h[d.Time.Format("2006-01-02")]; ok && !h.Special {
		return 1, nil
	}
	return 0, nil
}

func (f fakeStore) HolidaysBetween(_ context.Context, arg db.HolidaysBetweenParams) ([]db.HolidaysBetweenRow, error) {
	var out []db.HolidaysBetweenRow
	for k, h := range f.h {
		d, _ := time.Parse("2006-01-02", k)
		if !d.Before(arg.FromDate.Time) && !d.After(arg.ToDate.Time) {
			out = append(out, db.HolidaysBetweenRow{HolidayDate: pgtype.Date{Time: d, Valid: true},
				Description: h.Description, IsSpecialSession: h.Special})
		}
	}
	return out, nil
}

func TestCalendarDBBacked(t *testing.T) {
	cal := NewCalendar(fakeStore{testHolidays}, ist)
	ctx := context.Background()
	check := func(now string, wantTrading, wantOpen bool) {
		t.Helper()
		td, err := cal.IsTradingDay(ctx, ts(now))
		if err != nil || td != wantTrading {
			t.Errorf("%s IsTradingDay = %v (%v), want %v", now, td, err, wantTrading)
		}
		op, err := cal.IsMarketOpen(ctx, ts(now))
		if err != nil || op != wantOpen {
			t.Errorf("%s IsMarketOpen = %v (%v), want %v", now, op, err, wantOpen)
		}
		// The pure and DB-backed paths must agree.
		if IsTradingDate(ts(now), testHolidays) != wantTrading {
			t.Errorf("%s IsTradingDate disagrees", now)
		}
	}
	check("2026-12-01 10:00", true, true)
	check("2026-12-01 09:14", true, false)
	check("2026-11-28 10:00", false, false) // Saturday
	check("2026-12-25 10:00", false, false) // Christmas
	check("2026-11-08 10:00", true, true)   // special Sunday session
	st, err := cal.Status(ctx, ts("2026-12-24 16:00"))
	if err != nil || st.NextOpen.Format("2006-01-02") != "2026-12-28" || st.NextHoliday.Date != "2026-12-25" {
		t.Fatalf("Status = %+v, %v", st, err)
	}
}
