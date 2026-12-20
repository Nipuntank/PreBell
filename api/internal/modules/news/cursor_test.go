package news

import (
	"testing"
	"time"
)

func TestFeedCursorRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 4, 1, 44, 0, 123, time.UTC)
	c := feedCursor{At: at, Kind: "filing", ID: 42}
	got, ok := parseCursor(c.String())
	if !ok || !got.At.Equal(at) || got.Kind != "filing" || got.ID != 42 {
		t.Fatalf("round trip: %+v %v", got, ok)
	}
	// Old clients send a bare timestamp: strict "before", no tie-break.
	got, ok = parseCursor(at.Format(time.RFC3339Nano))
	if !ok || got.Kind != "" || got.ID != 0 {
		t.Fatalf("bare timestamp: %+v %v", got, ok)
	}
	if _, ok := parseCursor("nonsense"); ok {
		t.Fatal("nonsense parsed")
	}
}

func TestPageOfTrimsExtraRow(t *testing.T) {
	mk := func(n int) []feedItem {
		out := make([]feedItem, n)
		for i := range out {
			out[i] = feedItem{Kind: "news", ID: int64(100 - i), PublishedAt: time.Unix(int64(1000-i), 0)}
		}
		return out
	}
	p := pageOf(mk(21), 20)
	if len(p["items"].([]feedItem)) != 20 || p["nextCursor"].(*string) == nil {
		t.Fatal("21 rows for limit 20 must give 20 items and a cursor")
	}
	p = pageOf(mk(20), 20)
	if p["nextCursor"].(*string) != nil {
		t.Fatal("exactly a full last page must not return a cursor")
	}
}
