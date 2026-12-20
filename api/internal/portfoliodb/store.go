// Package portfoliodb applies the pure portfolio maths (internal/portfolio) to the database:
// position recompute after every transaction change, valuation of a user's holdings, corporate-action
// application and NAV history backfill. Every per-user function takes the user id and filters by it.
package portfoliodb

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/portfolio"
)

// Pos identifies a position (one instrument or scheme in one account).
type Pos struct {
	AccountID    int64
	InstrumentID *int64
	SchemeCode   *int32
}

func Date(t time.Time) pgtype.Date {
	return pgtype.Date{Time: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}

func FromDate(d pgtype.Date) time.Time {
	return time.Date(d.Time.Year(), d.Time.Month(), d.Time.Day(), 0, 0, 0, 0, time.UTC)
}

func Today(loc *time.Location) time.Time {
	n := time.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func nd(v *decimal.Decimal) decimal.NullDecimal {
	if v == nil {
		return decimal.NullDecimal{}
	}
	return decimal.NullDecimal{Decimal: *v, Valid: true}
}

func pd(v decimal.NullDecimal) *decimal.Decimal {
	if !v.Valid {
		return nil
	}
	x := v.Decimal
	return &x
}

// TxnFromRow converts a stored transaction to the engine's form.
func TxnFromRow(t db.PortfolioTxn) portfolio.Txn {
	return portfolio.Txn{
		ID: t.ID, Date: FromDate(t.TxnDate), Kind: t.Kind, Qty: t.Qty,
		Price: pd(t.Price), Charges: t.Charges, Amount: pd(t.Amount),
	}
}

// CorpActions loads split/bonus actions of an instrument with ex_date <= today.
func CorpActions(ctx context.Context, q *db.Queries, instrumentID *int64, today time.Time) ([]portfolio.CorpAction, error) {
	if instrumentID == nil {
		return nil, nil
	}
	rows, err := q.InstrumentCorpActions(ctx, db.InstrumentCorpActionsParams{InstrumentID: *instrumentID, ExDate: Date(today)})
	if err != nil {
		return nil, err
	}
	out := make([]portfolio.CorpAction, 0, len(rows))
	for _, r := range rows {
		if !r.RatioFrom.Valid || !r.RatioTo.Valid {
			continue
		}
		out = append(out, portfolio.CorpAction{ID: r.ID, Kind: r.Kind, ExDate: FromDate(r.ExDate), RatioFrom: r.RatioFrom.Decimal, RatioTo: r.RatioTo.Decimal})
	}
	return out, nil
}

// RecomputePosition replays the position's transactions (FIFO + splits/bonus) and rewrites its lots and
// holding row. Call inside the same DB transaction as the change. No transactions left → holding removed.
// Returns *portfolio.OversellError / portfolio.ErrBadTxn for invalid sequences (caller rolls back).
func RecomputePosition(ctx context.Context, q *db.Queries, userID uuid.UUID, p Pos, today time.Time) (*db.Holding, error) {
	txRows, err := q.ListPosTxns(ctx, db.ListPosTxnsParams{UserID: userID, AccountID: p.AccountID, InstrumentID: p.InstrumentID, SchemeCode: p.SchemeCode})
	if err != nil {
		return nil, err
	}
	if err := q.DeletePosLots(ctx, db.DeletePosLotsParams{UserID: userID, AccountID: p.AccountID, InstrumentID: p.InstrumentID, SchemeCode: p.SchemeCode}); err != nil {
		return nil, err
	}
	existing, err := q.GetHoldingByPos(ctx, db.GetHoldingByPosParams{UserID: userID, AccountID: p.AccountID, InstrumentID: p.InstrumentID, SchemeCode: p.SchemeCode})
	hasExisting := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if len(txRows) == 0 {
		if hasExisting {
			if _, err := q.DeleteHolding(ctx, db.DeleteHoldingParams{ID: existing.ID, UserID: userID}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	txns := make([]portfolio.Txn, len(txRows))
	mode := "import"
	for i, t := range txRows {
		txns[i] = TxnFromRow(t)
		if t.Source == "manual" || t.Source == "sip_generator" {
			mode = "detailed"
		}
	}
	cas, err := CorpActions(ctx, q, p.InstrumentID, today)
	if err != nil {
		return nil, err
	}
	res, err := portfolio.Recompute(txns, cas)
	if err != nil {
		return nil, err
	}
	for _, l := range res.Lots {
		if err := q.InsertLot(ctx, db.InsertLotParams{
			UserID: userID, AccountID: p.AccountID, InstrumentID: p.InstrumentID, SchemeCode: p.SchemeCode,
			BuyTxnID: l.BuyTxnID, BuyDate: Date(l.BuyDate), QtyOpen: l.Qty, CostPerUnit: l.CostPerUnit,
		}); err != nil {
			return nil, err
		}
	}
	if hasExisting {
		h, err := q.UpdateHolding(ctx, db.UpdateHoldingParams{
			ID: existing.ID, UserID: userID, Qty: res.Qty, AvgCost: res.AvgCost, EntryMode: mode, AsOf: Date(today), RealisedPnl: res.Realised,
		})
		return &h, err
	}
	h, err := q.InsertHolding(ctx, db.InsertHoldingParams{
		UserID: userID, AccountID: p.AccountID, InstrumentID: p.InstrumentID, SchemeCode: p.SchemeCode,
		Qty: res.Qty, AvgCost: res.AvgCost, EntryMode: mode, AsOf: Date(today), RealisedPnl: res.Realised,
	})
	return &h, err
}

// AdjustSnapshotForActions brings a holdings-only (qty + avg cost) position stated as of asOf up to date
// with splits/bonuses whose ex-date is after asOf. Returns the new qty, avg and as-of date.
func AdjustSnapshotForActions(qty, avg decimal.Decimal, asOf time.Time, cas []portfolio.CorpAction) (decimal.Decimal, decimal.Decimal, time.Time) {
	for _, c := range cas {
		if c.ExDate.After(asOf) {
			qty, avg = portfolio.AdjustSnapshot(qty, avg, c)
			asOf = c.ExDate
		}
	}
	return qty, avg, asOf
}

// ApplyCorporateActions is the system job: for every split/bonus with ex_date <= today not yet applied,
// adjust snapshot holdings stated before the ex-date and recompute every transaction-backed position of
// that instrument, then stamp applied_at. Each action is applied in its own DB transaction, once.
func ApplyCorporateActions(ctx context.Context, pool interface {
	Begin(context.Context) (pgx.Tx, error)
}, q *db.Queries, today time.Time) (int, error) {
	pending, err := q.PendingCorpActions(ctx, Date(today))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range pending {
		if err := applyOne(ctx, pool, q, a, today); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func applyOne(ctx context.Context, pool interface {
	Begin(context.Context) (pgx.Tx, error)
}, q *db.Queries, a db.PendingCorpActionsRow, today time.Time) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	qt := q.WithTx(tx)
	if a.RatioFrom.Valid && a.RatioTo.Valid {
		ca := portfolio.CorpAction{ID: a.ID, Kind: a.Kind, ExDate: FromDate(a.ExDate), RatioFrom: a.RatioFrom.Decimal, RatioTo: a.RatioTo.Decimal}
		instr := a.InstrumentID
		snaps, err := qt.SnapshotHoldingsBefore(ctx, db.SnapshotHoldingsBeforeParams{InstrumentID: &instr, AsOf: a.ExDate})
		if err != nil {
			return err
		}
		for _, h := range snaps {
			nq, na := portfolio.AdjustSnapshot(h.Qty, h.AvgCost, ca)
			if err := qt.AdjustSnapshotHolding(ctx, db.AdjustSnapshotHoldingParams{ID: h.ID, Qty: nq, AvgCost: na, AsOf: a.ExDate}); err != nil {
				return err
			}
		}
		positions, err := qt.PositionsWithTxns(ctx, &instr)
		if err != nil {
			return err
		}
		for _, p := range positions {
			if _, err := RecomputePosition(ctx, qt, p.UserID, Pos{AccountID: p.AccountID, InstrumentID: &instr}, today); err != nil {
				return err
			}
		}
	}
	if err := qt.MarkCorpActionApplied(ctx, a.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
