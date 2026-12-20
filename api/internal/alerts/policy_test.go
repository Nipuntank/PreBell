package alerts

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
)

var ist = func() *time.Location { l, _ := time.LoadLocation("Asia/Kolkata"); return l }()

func at(hh, mm int) time.Time { return time.Date(2026, 12, 2, hh, mm, 0, 0, ist) }

func TestQuietHoursOvernight(t *testing.T) {
	from, to := 22*60+30, 7*60+30 // 22:30–07:30
	cases := []struct {
		h, m int
		in   bool
	}{{22, 29, false}, {22, 30, true}, {23, 59, true}, {0, 0, true}, {3, 0, true}, {7, 29, true}, {7, 30, false}, {12, 0, false}}
	for _, c := range cases {
		if got := InQuiet(at(c.h, c.m), from, to); got != c.in {
			t.Errorf("%02d:%02d in quiet = %v, want %v", c.h, c.m, got, c.in)
		}
	}
	// same-day window 13:00–14:00, and disabled window (from == to)
	if !InQuiet(at(13, 30), 13*60, 14*60) || InQuiet(at(14, 0), 13*60, 14*60) || InQuiet(at(3, 0), 0, 0) {
		t.Error("same-day / disabled window")
	}
	// quiet end: 23:00 → next day 07:30; 03:00 → same day 07:30
	if e := QuietEnd(at(23, 0), from, to); !e.Equal(time.Date(2026, 12, 3, 7, 30, 0, 0, ist)) {
		t.Errorf("QuietEnd(23:00) = %v", e)
	}
	if e := QuietEnd(at(3, 0), from, to); !e.Equal(at(7, 30)) {
		t.Errorf("QuietEnd(03:00) = %v", e)
	}
}

func TestDecide(t *testing.T) {
	st := DefaultSettings()
	noon, night := at(12, 0), at(23, 15)
	ev := func(sev string) EventInfo {
		return EventInfo{Kind: KindPriceMove, Severity: sev, CreatedAt: noon.Add(-time.Minute)}
	}
	evN := func(sev string) EventInfo {
		return EventInfo{Kind: KindPriceMove, Severity: sev, CreatedAt: night.Add(-time.Minute)}
	}

	check := func(name string, d Decision, act, reason string) {
		t.Helper()
		if d.Action != act || d.Reason != reason {
			t.Errorf("%s: got %s/%s want %s/%s", name, d.Action, d.Reason, act, reason)
		}
	}
	check("normal at noon", Decide(ev("normal"), st, true, false, 0, noon), ActSend, "")
	check("digest severity", Decide(ev("digest"), st, true, false, 0, noon), ActDigest, "digest")
	d := Decide(evN("normal"), st, true, false, 0, night)
	check("normal in quiet hours", d, ActHold, "quiet_hours")
	if !d.NotBefore.Equal(time.Date(2026, 12, 3, 7, 30, 0, 0, ist)) {
		t.Errorf("hold until %v", d.NotBefore)
	}
	check("critical in quiet (allowed)", Decide(evN("critical"), st, true, false, 0, night), ActSend, "")
	noCrit := st
	noCrit.CriticalInQuiet = false
	check("critical in quiet (not allowed)", Decide(evN("critical"), noCrit, true, false, 0, night), ActHold, "quiet_hours")

	// daily cap: the 21st normal alert goes to the brief, critical still goes out
	check("cap reached", Decide(ev("normal"), st, true, false, 20, noon), ActDigest, "daily_cap")
	check("under cap", Decide(ev("normal"), st, true, false, 19, noon), ActSend, "")
	check("critical over cap", Decide(ev("critical"), st, true, false, 25, noon), ActSend, "")

	muted := st
	mu := noon.Add(time.Hour)
	muted.MutedUntil = &mu
	check("/mute", Decide(ev("critical"), muted, true, false, 0, noon), ActDigest, "muted")
	past := noon.Add(-time.Hour)
	muted.MutedUntil = &past
	check("mute expired", Decide(ev("normal"), muted, true, false, 0, noon), ActSend, "")

	check("symbol muted", Decide(ev("critical"), st, true, true, 0, noon), ActMute, "muted_symbol")
	check("not linked", Decide(ev("normal"), st, false, false, 0, noon), ActDigest, "not_linked")
	off := st
	off.Enabled = false
	check("channel off", Decide(ev("normal"), off, true, false, 0, noon), ActDigest, "channel_off")
	r := DefaultSettings()
	r.Routing = map[string]string{KindPriceMove: "brief", KindNavDrop: "off"}
	check("routing brief", Decide(ev("normal"), r, true, false, 0, noon), ActDigest, "routing_brief")
	check("routing off", Decide(EventInfo{Kind: KindNavDrop, Severity: "normal", CreatedAt: noon}, r, true, false, 0, noon), ActMute, "routing_off")
	old := EventInfo{Kind: KindPriceMove, Severity: "critical", CreatedAt: noon.Add(-25 * time.Hour)}
	check("older than 24h", Decide(old, st, true, false, 0, noon), ActDigest, "expired")
	job := EventInfo{Kind: KindJobFailure, Severity: "critical", CreatedAt: night}
	check("job failure ignores quiet/cap", Decide(job, noCrit, true, false, 99, night), ActSend, "")
}

func TestThresholdFollowUps(t *testing.T) {
	levels := Levels(3, 5) // holding: 3 normal, 5 critical, 10 follow-up
	if len(levels) != 3 || levels[2] != 10 {
		t.Fatalf("levels = %v", levels)
	}
	steps := []struct {
		move float64
		want float64
		ok   bool
	}{
		{1.2, 0, false},  // below threshold
		{3.1, 3, true},   // first alert at 3%
		{3.8, 0, false},  // same threshold again today → nothing
		{-4.0, 0, false}, // still the 3% band (absolute move)
		{6.5, 5, true},   // crosses the next threshold → follow-up (critical)
		{4.0, 0, false},  // falling back never re-alerts a lower band
		{12, 10, true},   // 2× critical
		{15, 0, false},
	}
	var done []float64
	for i, s := range steps {
		got, ok := NextLevel(levels, s.move, done)
		if ok != s.ok || got != s.want {
			t.Fatalf("step %d move %.1f: got %v,%v want %v,%v (done %v)", i, s.move, got, ok, s.want, s.ok, done)
		}
		if ok {
			done = append(done, got)
		}
	}
	// a gap straight to 7% alerts once at 5 (critical) — not 3 then 5
	if l, ok := NextLevel(levels, 7, nil); !ok || l != 5 {
		t.Fatalf("jump: %v %v", l, ok)
	}
	// starred: single tier → 5, 10
	if s := Levels(5, 0); len(s) != 2 || s[1] != 10 {
		t.Fatalf("starred levels %v", s)
	}
	// done levels parsed back from dedupe keys (one per instrument per threshold per day)
	prefix := "price_move:2026-12-02:42:"
	keys := []string{prefix + "3", prefix + "5", "price_move:2026-12-02:420:10", prefix + "x"}
	got := DoneLevels(keys, prefix)
	if len(got) != 2 || got[0] != 3 || got[1] != 5 {
		t.Fatalf("DoneLevels = %v", got)
	}
	if LevelKey(1.5) != "1.5" || LevelKey(3) != "3" {
		t.Fatal("LevelKey")
	}
}

func TestLimiter(t *testing.T) {
	l := &Limiter{PerChat: time.Second, Global: 40 * time.Millisecond}
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if d := l.Reserve(1, t0); d != 0 {
		t.Fatalf("first = %v", d)
	}
	if d := l.Reserve(1, t0); d != time.Second { // same chat: 1 msg/s
		t.Fatalf("same chat = %v", d)
	}
	if d := l.Reserve(2, t0); d != 80*time.Millisecond { // other chat: only the global spacing (2 already booked)
		t.Fatalf("other chat = %v", d)
	}
	// 25 different chats in the same instant → spread over ~1 s (≈25/s overall)
	l2 := NewLimiter()
	var last time.Duration
	for c := int64(0); c < 25; c++ {
		last = l2.Reserve(100+c, t0)
	}
	if last != 24*40*time.Millisecond {
		t.Fatalf("25th slot = %v", last)
	}
	// after waiting, the chat is free again
	if d := l.Reserve(1, t0.Add(3*time.Second)); d != 0 {
		t.Fatalf("after wait = %v", d)
	}
}

func TestTargetHit(t *testing.T) {
	d := decimal.RequireFromString
	p := func(price, prev string) *PricePoint {
		pr := d(prev)
		return &PricePoint{Price: d(price), Prev: &pr}
	}
	if !targetHit(p("101", "99"), d("100"), "") || targetHit(p("101", "100.5"), d("100"), "") {
		t.Error("star target crossing (EOD)")
	}
	lo, hi := d("95"), d("104")
	live := &PricePoint{Price: d("100"), Low: &lo, High: &hi, Live: true}
	if !targetHit(live, d("103"), "above") || targetHit(live, d("105"), "above") || !targetHit(live, d("96"), "below") {
		t.Error("directional target with intraday range")
	}
}

func TestMetalChanges(t *testing.T) {
	dt := func(s string) time.Time { v, _ := time.Parse("2006-01-02", s); return v }
	rows := []db.MetalRecentRow{
		{Metal: "gold_999", RateDate: pgDate(dt("2026-12-02")), Session: "am", RateInr: decimal.NewFromInt(130000), Unit: "10g"},
		{Metal: "gold_999", RateDate: pgDate(dt("2026-12-01")), Session: "pm", RateInr: decimal.NewFromInt(128000), Unit: "10g"},
		{Metal: "gold_999", RateDate: pgDate(dt("2026-12-01")), Session: "am", RateInr: decimal.NewFromInt(127000), Unit: "10g"},
	}
	c := MetalChanges(rows)["gold_999"]
	if c.Prev.IntPart() != 128000 || c.ChangePct.String() != "1.56" {
		t.Fatalf("metal change = %+v", c)
	}
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }
