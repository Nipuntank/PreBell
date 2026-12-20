package market

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func pd(s string) pgtype.Date {
	t, _ := time.Parse("2006-01-02", s)
	return pgtype.Date{Time: t, Valid: true}
}

var ist, _ = time.LoadLocation("Asia/Kolkata")

func TestPickIndexEOD(t *testing.T) {
	today := time.Date(2026, 12, 1, 10, 0, 0, 0, ist)
	closes := []closeRow{{Date: pd("2026-11-30").Time, Close: d("26150.55")}, {Date: pd("2026-11-27").Time, Close: d("25607.2")}}
	v := pickIndex(closes, nil, today, ist)
	if v.Source != "eod" || v.Value.String() != "26150.55" || v.Change.String() != "543.35" || v.ChangePct.String() != "2.12" || *v.AsOf != "2026-11-30" {
		t.Fatalf("%+v", v)
	}
	// Only one close known → derive change from the stored change %.
	one := []closeRow{{Date: pd("2026-11-30").Time, Close: d("110"), ChangePct: decimal.NullDecimal{Decimal: d("10"), Valid: true}}}
	v = pickIndex(one, nil, today, ist)
	if v.Change.String() != "10" || v.ChangePct.String() != "10" {
		t.Fatalf("%+v", v)
	}
	if v := pickIndex(nil, nil, today, ist); v.Source != "none" || v.Value != nil {
		t.Fatalf("%+v", v)
	}
}

func TestPickIndexLive(t *testing.T) {
	today := time.Date(2026, 12, 1, 10, 0, 0, 0, ist)
	closes := []closeRow{{Date: pd("2026-11-30").Time, Close: d("26150.55")}}
	q := &db.QuoteLatest{Ltp: d("26200"), PrevClose: decimal.NullDecimal{Decimal: d("26150.55"), Valid: true},
		QuotedAt: pgtype.Timestamptz{Time: today.Add(-5 * time.Minute), Valid: true}}
	v := pickIndex(closes, q, today, ist)
	if v.Source != "live" || v.Value.String() != "26200" || v.Change.String() != "49.45" || v.ChangePct.String() != "0.19" {
		t.Fatalf("%+v", v)
	}
	// A stale quote from yesterday loses to the EOD close.
	q.QuotedAt.Time = today.AddDate(0, 0, -1)
	if v := pickIndex(closes, q, today, ist); v.Source != "eod" {
		t.Fatalf("stale quote used: %+v", v)
	}
}

func TestSeriesStatsAndRange(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	pts := []Point{
		{Time: "2025-11-28", Close: 80},                           // just over a year back → base for 1Y return
		{Time: "2025-12-05", Close: 90, High: f(120), Low: f(85)}, // inside 52w window
		{Time: "2026-10-30", Close: 95},                           // ~1 month back → base for 1M return
		{Time: "2026-11-27", Close: 98},
		{Time: "2026-11-30", Close: 100, Low: f(70)},
	}
	st := SeriesStats(pts)
	if *st.High52w != 120 || *st.Low52w != 70 || *st.LastClose != 100 || *st.PrevClose != 98 {
		t.Fatalf("%+v", st)
	}
	if int(*st.Return1y+0.5) != 25 || int(*st.Return1m*100+0.5) != 526 {
		t.Fatalf("returns 1y=%v 1m=%v", *st.Return1y, *st.Return1m)
	}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, ist)
	for in, want := range map[string]string{"1m": "2026-11-01", "6M": "2026-06-01", "": "2025-12-01", "5Y": "2021-12-01", "junk": "2025-12-01",
		"3m": "2026-09-01", "3Y": "2023-12-01"} {
		got, _ := RangeStart(in, now)
		if got.Format("2006-01-02") != want {
			t.Errorf("range %q → %s, want %s", in, got.Format("2006-01-02"), want)
		}
	}
}
