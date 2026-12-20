package portfolio

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"prebell/api/internal/analysis"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	"prebell/api/internal/portfoliodb"
)

type buyReq struct {
	Date    string           `json:"date"`
	Qty     decimal.Decimal  `json:"qty"`
	Price   decimal.Decimal  `json:"price"`
	Charges *decimal.Decimal `json:"charges"`
}

type convertReq struct {
	Buys []buyReq `json:"buys"`
}

func (s *handlers) convertHolding(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var req convertReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	today := s.today()
	buys := make([]analysis.DatedBuy, 0, len(req.Buys))
	for i, b := range req.Buys {
		d, err := time.Parse("2006-01-02", strings.TrimSpace(b.Date))
		if err != nil {
			fail(w, badRequest(fmt.Sprintf("buy %d: date must be YYYY-MM-DD", i+1)))
			return
		}
		ch := decimal.Zero
		if b.Charges != nil {
			ch = *b.Charges
		}
		buys = append(buys, analysis.DatedBuy{Date: d, Qty: b.Qty, Price: b.Price, Charges: ch})
	}
	var hold *db.Holding
	var txns []db.PortfolioTxn
	err = s.inTx(r.Context(), func(q *db.Queries) error {
		h, err := q.GetHolding(r.Context(), db.GetHoldingParams{ID: id, UserID: user})
		if err != nil {
			return err // pgx.ErrNoRows → 404 (also for another user's holding)
		}
		existing, err := q.ListPosTxns(r.Context(), db.ListPosTxnsParams{UserID: user, AccountID: h.AccountID, InstrumentID: h.InstrumentID, SchemeCode: h.SchemeCode})
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			return conflict("has_transactions", "This holding already has dated transactions")
		}
		if err := analysis.ValidateConversion(h.Qty, buys, today); err != nil {
			return badRequest(err.Error())
		}
		note := "Added with \"Add buy dates\""
		for _, b := range buys {
			price, amt := b.Price, b.Qty.Mul(b.Price).Round(2)
			t, err := q.InsertTxn(r.Context(), db.InsertTxnParams{UserID: user, AccountID: h.AccountID, InstrumentID: h.InstrumentID,
				SchemeCode: h.SchemeCode, TxnDate: portfoliodb.Date(b.Date), Kind: "buy", Qty: b.Qty, Price: nullDec(&price),
				Charges: b.Charges, Amount: nullDec(&amt), Source: "manual", Note: &note})
			if err != nil {
				return err
			}
			txns = append(txns, t)
		}
		hold, err = portfoliodb.RecomputePosition(r.Context(), q, user, posOf(h.AccountID, h.InstrumentID, h.SchemeCode), today)
		if err != nil {
			return err
		}
		// A split/bonus between a buy date and today changes the replayed quantity: the user entered
		// today's (post-split) units, but the replay multiplies them again. Refuse rather than inflate.
		if hold == nil || !hold.Qty.Equal(h.Qty) {
			got := "0"
			if hold != nil {
				got = hold.Qty.String()
			}
			return &apiError{status: http.StatusUnprocessableEntity, code: "qty_changed_by_corporate_action",
				msg: fmt.Sprintf("After applying splits/bonuses since these dates the quantity would be %s, not %s. Enter each buy's quantity as it was on the buy date.", got, h.Qty.String())}
		}
		return nil
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"holding": hold, "txns": txns})
}
