package quotes

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/market/angel"
)

type memStore struct {
	targets  []db.LiveQuoteTargetsRow
	latest   map[int64]db.UpsertQuoteLatestParams
	intraday []db.InsertQuoteIntradayParams
}

func (m *memStore) LiveQuoteTargets(context.Context) ([]db.LiveQuoteTargetsRow, error) {
	return m.targets, nil
}
func (m *memStore) UpsertQuoteLatest(_ context.Context, a db.UpsertQuoteLatestParams) error {
	m.latest[a.InstrumentID] = a
	return nil
}
func (m *memStore) InsertQuoteIntraday(_ context.Context, a db.InsertQuoteIntradayParams) error {
	m.intraday = append(m.intraday, a)
	return nil
}

func TestRefresh(t *testing.T) {
	st := &memStore{latest: map[int64]db.UpsertQuoteLatestParams{}, targets: []db.LiveQuoteTargetsRow{
		{ID: 1, AngelToken: "99926000", Kind: "index"},
		{ID: 2, AngelToken: "BSE:99919000", Kind: "index"},
		{ID: 3, AngelToken: "1594", Kind: "stock"},
	}}
	fake := &angel.Fake{Data: map[string]angel.Quote{
		"NSE:99926000": {LTP: decimal.RequireFromString("26150.55"), PrevClose: decimal.RequireFromString("25607.2"),
			ChangePct: decimal.RequireFromString("2.12")},
		"BSE:99919000": {LTP: decimal.RequireFromString("85000")},
		// token 1594 missing from the response (e.g. suspended) → skipped
	}}
	now := time.Date(2026, 12, 1, 10, 7, 30, 0, time.FixedZone("IST", 19800))
	n, detail, err := Refresh(context.Background(), st, fake, now)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v detail=%v", n, err, detail)
	}
	if st.latest[1].Ltp.String() != "26150.55" || st.latest[2].Ltp.String() != "85000" {
		t.Fatalf("latest = %+v", st.latest)
	}
	if got := st.intraday[0].QuotedAt.Time; !got.Equal(time.Date(2026, 12, 1, 10, 5, 0, 0, time.FixedZone("IST", 19800))) {
		t.Fatalf("intraday slot = %v, want 10:05 IST", got)
	}
	if fake.Calls != 1 {
		t.Fatalf("calls = %d", fake.Calls)
	}
}

func TestRefreshNoTargets(t *testing.T) {
	st := &memStore{latest: map[int64]db.UpsertQuoteLatestParams{}}
	fake := &angel.Fake{}
	n, _, err := Refresh(context.Background(), st, fake, time.Now())
	if err != nil || n != 0 || fake.Calls != 0 {
		t.Fatalf("n=%d err=%v calls=%d", n, err, fake.Calls)
	}
}
