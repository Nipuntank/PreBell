// Package quotes refreshes live quotes (Angel One) into quote_latest + quote_intraday.
package quotes

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/market/angel"
)

// Store is the subset of *db.Queries the refresh needs.
type Store interface {
	LiveQuoteTargets(ctx context.Context) ([]db.LiveQuoteTargetsRow, error)
	UpsertQuoteLatest(ctx context.Context, arg db.UpsertQuoteLatestParams) error
	InsertQuoteIntraday(ctx context.Context, arg db.InsertQuoteIntradayParams) error
}

func nd(d decimal.Decimal) decimal.NullDecimal { return decimal.NullDecimal{Decimal: d, Valid: true} }

// Refresh pulls quotes for indices + tracked instruments and stores them. now is the tick time;
// intraday points are stamped on the 5-minute boundary so re-running a tick is idempotent.
func Refresh(ctx context.Context, st Store, c angel.QuoteClient, now time.Time) (int, map[string]any, error) {
	targets, err := st.LiveQuoteTargets(ctx)
	if err != nil {
		return 0, nil, err
	}
	if len(targets) == 0 {
		return 0, map[string]any{"targets": 0, "note": "no instruments have angel_token (run instrument_master with ANGEL_API_KEY set)"}, nil
	}
	tokens := map[string][]string{}
	ids := map[string]int64{}
	for _, t := range targets {
		ex, tok := angel.SplitToken(t.AngelToken)
		tokens[ex] = append(tokens[ex], tok)
		ids[ex+":"+tok] = t.ID
	}
	qs, err := c.Quotes(ctx, tokens)
	if err != nil {
		return 0, nil, err
	}
	slot := now.Truncate(5 * time.Minute)
	ts := pgtype.Timestamptz{Time: now, Valid: true}
	n := 0
	for _, q := range qs {
		id, ok := ids[q.Exchange+":"+q.Token]
		if !ok || q.LTP.IsZero() {
			continue
		}
		vol := q.Volume
		if err := st.UpsertQuoteLatest(ctx, db.UpsertQuoteLatestParams{
			InstrumentID: id, Ltp: q.LTP, ChangeAbs: nd(q.Change), ChangePct: nd(q.ChangePct),
			DayOpen: nd(q.Open), DayHigh: nd(q.High), DayLow: nd(q.Low), PrevClose: nd(q.PrevClose),
			Volume: &vol, QuotedAt: ts,
		}); err != nil {
			return n, nil, err
		}
		if err := st.InsertQuoteIntraday(ctx, db.InsertQuoteIntradayParams{
			InstrumentID: id, QuotedAt: pgtype.Timestamptz{Time: slot, Valid: true}, Ltp: q.LTP,
		}); err != nil {
			return n, nil, err
		}
		n++
	}
	return n, map[string]any{"targets": len(targets), "quotes": len(qs), "stored": n}, nil
}
