package impact

// Read-only check of the confidence-score loader against the local database (no writes):
//
//	PREBELL_PG_TEST=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test -run TestScoreInputsPG -v ./internal/impact/

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestScoreInputsPG(t *testing.T) {
	dsn := os.Getenv("PREBELL_PG_TEST")
	if dsn == "" {
		t.Skip("set PREBELL_PG_TEST to run against a local database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	rows, err := pool.Query(ctx, `select ni.id, case when ni.news_id is null then 'filing' else 'news' end, coalesce(ni.news_id, ni.filing_id),
		ni.instrument_id, ni.direction, ni.confidence, coalesce(ni.event_type, 'other'), coalesce(ni.published_at, ni.created_at),
		coalesce(i.nse_symbol, '')
		from news_impact ni join instrument i on i.id = ni.instrument_id order by ni.id desc limit 8`)
	if err != nil {
		t.Fatal(err)
	}
	var refs []ScoreRef
	var syms []string
	for rows.Next() {
		var r ScoreRef
		var sym string
		if err := rows.Scan(&r.ImpactID, &r.ItemKind, &r.ItemID, &r.InstrumentID, &r.Direction, &r.AIConfidence, &r.EventType, &r.PublishedAt, &sym); err != nil {
			t.Fatal(err)
		}
		r.Kind = ScoreImpact
		refs, syms = append(refs, r), append(syms, sym)
	}
	rows.Close()
	if len(refs) == 0 {
		t.Skip("no news_impact rows")
	}
	for i, r := range refs {
		in, err := LoadScoreInputs(ctx, pool, r)
		if err != nil {
			t.Fatalf("impact %d: %v", r.ImpactID, err)
		}
		s := ConfidenceScore(in)
		if s.Value < 5 || s.Value > 95 || s.Why == "" {
			t.Fatalf("impact %d: %+v", r.ImpactID, s)
		}
		t.Logf("%-10s impact %d %s/%s → %d/100 · %s", syms[i], r.ImpactID, r.Direction, r.AIConfidence, s.Value, s.Why)
	}
	// a signal score for a stock with a live signal
	var iid int64
	if err := pool.QueryRow(ctx, `select instrument_id from signal_daily where not is_backfill order by signal_date desc limit 1`).Scan(&iid); err == nil {
		in, err := LoadScoreInputs(ctx, pool, ScoreRef{Kind: ScoreSignal, InstrumentID: iid, Direction: "buy", PublishedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		s := ConfidenceScore(in)
		t.Logf("signal buy on %d → %d/100 · %s", iid, s.Value, s.Why)
	}
}
