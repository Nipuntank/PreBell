package audit

import (
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestParseQuery(t *testing.T) {
	ist, _ := time.LoadLocation("Asia/Kolkata")
	user := uuid.New()

	p, err := ParseQuery(url.Values{}, user, ist)
	if err != nil || p.RowLimit != DefaultLimit || p.Entity != nil || p.BeforeID != nil || p.FromAt.Valid {
		t.Fatalf("defaults: %+v %v", p, err)
	}

	p, err = ParseQuery(url.Values{
		"entity": {"holding"}, "action": {"update"}, "from": {"2026-12-01"}, "to": {"2026-12-03"},
		"q": {"50%_off"}, "limit": {"500"}, "before": {"42"},
	}, user, ist)
	if err != nil {
		t.Fatal(err)
	}
	if *p.Entity != "holding" || *p.Action != "update" || *p.BeforeID != 42 || p.RowLimit != MaxLimit {
		t.Fatalf("parsed %+v", p)
	}
	if want := time.Date(2026, 12, 1, 0, 0, 0, 0, ist); !p.FromAt.Time.Equal(want) {
		t.Fatalf("from %v want %v", p.FromAt.Time, want)
	}
	if want := time.Date(2026, 12, 4, 0, 0, 0, 0, ist); !p.ToAt.Time.Equal(want) { // "to" day is inclusive
		t.Fatalf("to %v want %v", p.ToAt.Time, want)
	}
	if *p.Q != `50\%\_off` {
		t.Fatalf("q not escaped: %s", *p.Q)
	}

	for _, bad := range []url.Values{
		{"entity": {"price_daily"}}, {"action": {"truncate"}}, {"from": {"01-12-2026"}},
		{"from": {"2026-12-05"}, "to": {"2026-12-01"}}, {"limit": {"0"}}, {"before": {"abc"}},
	} {
		if _, err := ParseQuery(bad, user, ist); !IsBadRequest(err) {
			t.Errorf("%v: want a BadRequestError, got %v", bad, err)
		}
	}
}
