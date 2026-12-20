package evening

// Runs against the local database (modtest.Pool skips without one). Read-only, apart from taking and
// releasing the chain's advisory lock.

import (
	"context"
	"testing"
	"time"

	"prebell/api/internal/modules/modtest"
)

func TestPGStoreStateAndLock(t *testing.T) {
	pool := modtest.Pool(t)
	defer pool.Close()
	ctx := context.Background()
	s := PGStore{Pool: pool, Loc: ist}
	now := time.Now().In(ist)
	st, err := s.State(ctx, dayOf(now), windowOpens(latestEvening(now)))
	if err != nil {
		t.Fatal(err)
	}
	if !st.LastBhav.IsZero() && (st.LastBhav.Location() != ist || st.LastBhav.Hour() != 0) {
		t.Fatalf("dates must be IST midnights: %v", st.LastBhav)
	}
	if st.Attempts < st.Failures {
		t.Fatalf("state %+v", st)
	}

	unlock, ok, err := s.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Skip("an evening_chain run holds the lock right now")
	}
	if _, ok2, err := s.Lock(ctx); err != nil || ok2 {
		t.Fatalf("second lock: ok=%v err=%v", ok2, err)
	}
	unlock()
	unlock2, ok, err := s.Lock(ctx)
	if err != nil || !ok {
		t.Fatalf("lock after unlock: ok=%v err=%v", ok, err)
	}
	unlock2()
}
