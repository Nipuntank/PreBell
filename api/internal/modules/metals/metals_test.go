package metals

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
)

func TestMetalSummary(t *testing.T) {
	row := func(m, date, sess, rate, unit string) db.MetalRatesSinceRow {
		return db.MetalRatesSinceRow{Metal: m, RateDate: pd(date), Session: sess, RateInr: d(rate), Unit: unit}
	}
	rows := []db.MetalRatesSinceRow{
		row("gold_999", "2026-11-27", "pm", "126299", "10g"),
		row("gold_999", "2026-11-30", "am", "125292", "10g"),
		row("gold_999", "2026-11-30", "pm", "125131", "10g"),
		row("silver_999", "2026-11-27", "am", "154300", "1kg"), // no PM that day → AM is the close
		row("silver_999", "2026-12-01", "am", "152369", "1kg"), // today: only AM so far
	}
	latest, hist := Summary(rows)
	if len(latest) != 2 || latest[0].Metal != "gold_999" || latest[1].Metal != "silver_999" {
		t.Fatalf("%+v", latest)
	}
	g := latest[0]
	if g.Rate.String() != "125131" || g.Session != "pm" || g.Change.String() != "-1168" || g.ChangePct.String() != "-0.92" || *g.PrevDate != "2026-11-27" {
		t.Fatalf("gold %+v", g)
	}
	s := latest[1]
	if s.Rate.String() != "152369" || s.Session != "am" || s.PrevRate.String() != "154300" || s.Unit != "1kg" {
		t.Fatalf("silver %+v", s)
	}
	if len(hist["gold_999"]) != 2 || hist["gold_999"][1].AM.String() != "125292" {
		t.Fatalf("history %+v", hist["gold_999"])
	}
}

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func pd(s string) pgtype.Date {
	t, _ := time.Parse("2006-01-02", s)
	return pgtype.Date{Time: t, Valid: true}
}
