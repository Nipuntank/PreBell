package portfolio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"prebell/api/internal/broker"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	"prebell/api/internal/importrun"
	"prebell/api/internal/portfolio"
	"prebell/api/internal/portfoliodb"
)

// envDeps are built once from env when routes are mounted (Routes).
type envDeps struct {
	varDir    string
	runner    importrun.Runner
	navSource portfoliodb.NavHistorySource
	sealer    *broker.Sealer
	sealerErr error
	angel     broker.AngelConfig
	angelAPI  broker.HoldingsClient
}

var env *envDeps

func newEnv() *envDeps {
	varDir := os.Getenv("VAR_DIR")
	if varDir == "" {
		varDir = "../var"
	}
	if abs, err := filepath.Abs(varDir); err == nil {
		varDir = abs
	}
	d := &envDeps{varDir: varDir, runner: importrun.FromEnv(varDir)}
	if os.Getenv("MF_NAV_BACKFILL") != "off" {
		d.navSource = portfoliodb.MFAPI{}
	}
	d.sealer, d.sealerErr = broker.NewSealer(os.Getenv("TOKEN_ENC_KEY"))
	d.angel = broker.AngelConfig{APIKey: os.Getenv("ANGEL_API_KEY"), RedirectURL: os.Getenv("ANGEL_REDIRECT_URL")}
	d.angelAPI = &broker.AngelClient{Cfg: d.angel}
	return d
}

type apiError struct {
	status int
	code   string
	msg    string
	extra  map[string]any
}

func (e *apiError) Error() string { return e.msg }

func badRequest(msg string) error {
	return &apiError{status: http.StatusBadRequest, code: "bad_request", msg: msg}
}

func notFound(what string) error {
	return &apiError{status: http.StatusNotFound, code: "not_found", msg: what + " not found"}
}

func conflict(code, msg string) error {
	return &apiError{status: http.StatusConflict, code: code, msg: msg}
}

// fail maps domain/db errors to HTTP responses without leaking internals.
func fail(w http.ResponseWriter, err error) {
	var ae *apiError
	var oe *portfolio.OversellError
	switch {
	case errors.As(err, &ae):
		body := map[string]any{"error": ae.msg, "code": ae.code}
		for k, v := range ae.extra {
			body[k] = v
		}
		httpx.WriteJSON(w, ae.status, body)
	case errors.Is(err, pgx.ErrNoRows):
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not found", "code": "not_found"})
	case errors.As(err, &oe):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": oe.Error(), "code": "oversell"})
	case errors.Is(err, portfolio.ErrBadTxn):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "code": "invalid_txn"})
	default:
		logErr("portfolio", err)
		httpx.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal error", "code": "internal"})
	}
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, notFound("item")
	}
	return id, nil
}

func (s *handlers) inTx(ctx context.Context, fn func(q *db.Queries) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(s.Q.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func decodeBody(r *http.Request, v any) error {
	if err := httpx.ReadJSON(r, v); err != nil {
		return badRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

func parseDay(s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, badRequest("dates must be YYYY-MM-DD")
	}
	return t, nil
}

func (s *handlers) today() time.Time { return portfoliodb.Today(s.Cfg.Location) }

func posOf(accountID int64, instr *int64, scheme *int32) portfoliodb.Pos {
	return portfoliodb.Pos{AccountID: accountID, InstrumentID: instr, SchemeCode: scheme}
}

// resolveAccount returns the user's account (404 if not theirs) or the default "Manual" account.
func resolveAccount(ctx context.Context, q *db.Queries, user uuid.UUID, id *int64) (int64, error) {
	if id != nil {
		a, err := q.GetAccount(ctx, db.GetAccountParams{ID: *id, UserID: user})
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, notFound("account")
		}
		return a.ID, err
	}
	a, err := q.FindAccount(ctx, db.FindAccountParams{UserID: user, Provider: "manual", Label: "Manual"})
	if err == nil {
		return a.ID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	a, err = q.CreateAccount(ctx, db.CreateAccountParams{UserID: user, Kind: "manual", Provider: "manual", Label: "Manual"})
	return a.ID, err
}

// checkSecurity validates exactly one of instrument / scheme and that it exists.
func checkSecurity(ctx context.Context, q *db.Queries, instr *int64, scheme *int32) error {
	if (instr == nil) == (scheme == nil) {
		return badRequest("give exactly one of instrumentId or schemeCode")
	}
	if instr != nil {
		if _, err := q.GetInstrument(ctx, *instr); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return badRequest("unknown instrumentId")
			}
			return err
		}
		return nil
	}
	if _, err := q.GetScheme(ctx, *scheme); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return badRequest("unknown schemeCode")
		}
		return err
	}
	return nil
}

func nullDec(v *decimal.Decimal) decimal.NullDecimal {
	if v == nil {
		return decimal.NullDecimal{}
	}
	return decimal.NullDecimal{Decimal: *v, Valid: true}
}

var accountKinds = map[string]bool{"demat": true, "mf_folio": true, "manual": true}

type accountReq struct {
	Kind              string  `json:"kind"`
	Provider          string  `json:"provider"`
	Label             string  `json:"label"`
	ExternalRefMasked *string `json:"externalRefMasked"`
}

func maskRef(s *string) *string {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	v := strings.TrimSpace(*s)
	if len(v) > 4 {
		v = "XXXX" + v[len(v)-4:]
	}
	return &v
}

func (s *handlers) listAccounts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Q.ListAccounts(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListAccountsRow{}
	}
	httpx.WriteJSON(w, http.StatusOK, rows)
}

func (s *handlers) createAccount(w http.ResponseWriter, r *http.Request) {
	var req accountReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	req.Label, req.Provider = strings.TrimSpace(req.Label), strings.ToLower(strings.TrimSpace(req.Provider))
	if req.Kind == "" {
		req.Kind = "demat"
	}
	if req.Label == "" || req.Provider == "" || !accountKinds[req.Kind] || len(req.Label) > 80 {
		fail(w, badRequest("label, provider and kind (demat | mf_folio | manual) are required"))
		return
	}
	a, err := s.Q.CreateAccount(r.Context(), db.CreateAccountParams{UserID: httpx.UserID(r), Kind: req.Kind, Provider: req.Provider,
		Label: req.Label, ExternalRefMasked: maskRef(req.ExternalRefMasked)})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			fail(w, conflict("duplicate", "an account with this provider and label already exists"))
			return
		}
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, a)
}

func (s *handlers) updateAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var req accountReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	if strings.TrimSpace(req.Label) == "" {
		fail(w, badRequest("label is required"))
		return
	}
	a, err := s.Q.UpdateAccount(r.Context(), db.UpdateAccountParams{ID: id, UserID: httpx.UserID(r), Label: strings.TrimSpace(req.Label),
		ExternalRefMasked: maskRef(req.ExternalRefMasked)})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, a)
}

// deleteAccount deletes one of the user's accounts and everything in it, in one transaction:
// holdings, transactions and tax lots go with it (ON DELETE CASCADE on holding/portfolio_txn/lot),
// a broker link keeps working but forgets the account (SET NULL). Another user's id → 404.
// Responds with what was removed so the UI can say so.
func (s *handlers) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	var label string
	var holdings, txns int
	err = s.inTx(r.Context(), func(q *db.Queries) error {
		a, err := q.GetAccount(r.Context(), db.GetAccountParams{ID: id, UserID: user})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("account")
		}
		if err != nil {
			return err
		}
		label = a.Label
		c, err := q.CountAccountContents(r.Context(), db.CountAccountContentsParams{AccountID: id, UserID: user})
		if err != nil {
			return err
		}
		holdings, txns = int(c.Holdings), int(c.Txns)
		n, err := q.DeleteAccount(r.Context(), db.DeleteAccountParams{ID: id, UserID: user})
		if err == nil && n == 0 {
			return notFound("account")
		}
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true, "label": label, "holdingsDeleted": holdings, "txnsDeleted": txns})
}

func (s *handlers) lookup(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	typ := r.URL.Query().Get("type")
	out := map[string]any{"instruments": []any{}, "schemes": []any{}}
	if len(q) < 2 {
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	var pats []string
	for _, f := range strings.Fields(q) {
		f = strings.NewReplacer("%", "", "_", "", "\\", "").Replace(f)
		if f != "" {
			pats = append(pats, "%"+f+"%")
		}
	}
	if len(pats) == 0 {
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	prefix := strings.NewReplacer("%", "", "_", "", "\\", "").Replace(q)
	if typ != "mf" {
		ins, err := s.Q.LookupInstruments(r.Context(), db.LookupInstrumentsParams{Prefix: prefix, Patterns: pats})
		if err != nil {
			fail(w, err)
			return
		}
		if ins != nil {
			out["instruments"] = ins
		}
	}
	if typ != "stock" {
		sc, err := s.Q.LookupSchemes(r.Context(), db.LookupSchemesParams{Prefix: prefix, Patterns: pats})
		if err != nil {
			fail(w, err)
			return
		}
		if sc != nil {
			out["schemes"] = sc
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

type holdingsResp struct {
	Holdings []portfoliodb.HoldingView `json:"holdings"`
	Totals   portfoliodb.Totals        `json:"totals"`
}

func summarize(hs []portfoliodb.HoldingView) portfoliodb.Totals {
	var t portfoliodb.Totals
	for _, h := range hs {
		t.Invested = t.Invested.Add(h.Invested)
		t.Value = t.Value.Add(h.Value)
		t.Realised = t.Realised.Add(h.RealisedPnL)
		if h.DayChange != nil {
			t.DayChange = t.DayChange.Add(*h.DayChange)
		}
	}
	t.PnL = t.Value.Sub(t.Invested)
	t.Unrealised = t.PnL
	if t.Invested.IsPositive() {
		p := t.PnL.Div(t.Invested).Mul(decimal.NewFromInt(100)).Round(2)
		t.PnLPct = &p
	}
	if prev := t.Value.Sub(t.DayChange); !t.DayChange.IsZero() && prev.IsPositive() {
		p := t.DayChange.Div(prev).Mul(decimal.NewFromInt(100)).Round(2)
		t.DayChangePct = &p
	}
	return t
}

func (s *handlers) listHoldingsFiltered(w http.ResponseWriter, r *http.Request, filter func(portfoliodb.HoldingView) bool) {
	hs, err := portfoliodb.LoadHoldings(r.Context(), s.Q, httpx.UserID(r), s.Cfg.Location)
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]portfoliodb.HoldingView, 0, len(hs))
	total := decimal.Zero
	for _, h := range hs {
		if filter(h) {
			out = append(out, h)
			total = total.Add(h.Value)
		}
	}
	// weight within the filtered list (e.g. % of the MF portfolio)
	for i := range out {
		out[i].Weight = portfolio.Weight(out[i].Value, total)
	}
	httpx.WriteJSON(w, http.StatusOK, holdingsResp{Holdings: out, Totals: summarize(out)})
}

func (s *handlers) listHoldings(w http.ResponseWriter, r *http.Request) {
	typ := r.URL.Query().Get("type")
	s.listHoldingsFiltered(w, r, func(h portfoliodb.HoldingView) bool {
		switch typ {
		case "stock":
			return h.AssetType != "mf"
		case "mf":
			return h.AssetType == "mf"
		}
		return true
	})
}

func (s *handlers) listMF(w http.ResponseWriter, r *http.Request) {
	s.listHoldingsFiltered(w, r, func(h portfoliodb.HoldingView) bool { return h.AssetType == "mf" })
}

type quickReq struct {
	AccountID    *int64           `json:"accountId"`
	InstrumentID *int64           `json:"instrumentId"`
	SchemeCode   *int32           `json:"schemeCode"`
	Qty          decimal.Decimal  `json:"qty"`
	AvgCost      *decimal.Decimal `json:"avgCost"`
	Amount       *decimal.Decimal `json:"amount"` // total invested; avg = amount / qty
}

// quickEntry adds a holding by qty + average price (or amount invested). If the same security is already
// a quick holding in that account, quantities are combined at the weighted average cost.
func (s *handlers) quickEntry(w http.ResponseWriter, r *http.Request) {
	var req quickReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	var out db.Holding
	err := s.inTx(r.Context(), func(q *db.Queries) error {
		if !req.Qty.IsPositive() {
			return badRequest("qty must be > 0")
		}
		var avg decimal.Decimal
		switch {
		case req.AvgCost != nil && !req.AvgCost.IsNegative():
			avg = *req.AvgCost
		case req.Amount != nil && req.Amount.IsPositive():
			avg = req.Amount.Div(req.Qty).Round(6)
		default:
			return badRequest("give avgCost or amount")
		}
		if err := checkSecurity(r.Context(), q, req.InstrumentID, req.SchemeCode); err != nil {
			return err
		}
		accID, err := resolveAccount(r.Context(), q, user, req.AccountID)
		if err != nil {
			return err
		}
		ex, err := q.GetHoldingByPos(r.Context(), db.GetHoldingByPosParams{UserID: user, AccountID: accID, InstrumentID: req.InstrumentID, SchemeCode: req.SchemeCode})
		if err == nil {
			txns, err := q.ListPosTxns(r.Context(), db.ListPosTxnsParams{UserID: user, AccountID: accID, InstrumentID: req.InstrumentID, SchemeCode: req.SchemeCode})
			if err != nil {
				return err
			}
			if len(txns) > 0 {
				return conflict("has_transactions", "This holding is tracked with dated transactions in this account — add a buy transaction instead")
			}
			qty := ex.Qty.Add(req.Qty)
			newAvg := ex.Qty.Mul(ex.AvgCost).Add(req.Qty.Mul(avg)).Div(qty).Round(6)
			out, err = q.UpdateHolding(r.Context(), db.UpdateHoldingParams{ID: ex.ID, UserID: user, Qty: qty, AvgCost: newAvg,
				EntryMode: "quick", AsOf: portfoliodb.Date(s.today()), RealisedPnl: ex.RealisedPnl})
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		out, err = q.InsertHolding(r.Context(), db.InsertHoldingParams{UserID: user, AccountID: accID, InstrumentID: req.InstrumentID,
			SchemeCode: req.SchemeCode, Qty: req.Qty, AvgCost: avg, EntryMode: "quick", AsOf: portfoliodb.Date(s.today())})
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

type holdingEditReq struct {
	Qty     decimal.Decimal `json:"qty"`
	AvgCost decimal.Decimal `json:"avgCost"`
}

// updateHolding edits qty / avg cost of a holding without transactions (quick or holdings import).
func (s *handlers) updateHolding(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var req holdingEditReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	var out db.Holding
	err = s.inTx(r.Context(), func(q *db.Queries) error {
		h, err := q.GetHolding(r.Context(), db.GetHoldingParams{ID: id, UserID: user})
		if err != nil {
			return err
		}
		txns, err := q.ListPosTxns(r.Context(), db.ListPosTxnsParams{UserID: user, AccountID: h.AccountID, InstrumentID: h.InstrumentID, SchemeCode: h.SchemeCode})
		if err != nil {
			return err
		}
		if len(txns) > 0 {
			return conflict("has_transactions", "Edit this holding's transactions instead")
		}
		if !req.Qty.IsPositive() || req.AvgCost.IsNegative() {
			return badRequest("qty must be > 0 and avgCost >= 0")
		}
		out, err = q.UpdateHolding(r.Context(), db.UpdateHoldingParams{ID: id, UserID: user, Qty: req.Qty, AvgCost: req.AvgCost,
			EntryMode: h.EntryMode, AsOf: portfoliodb.Date(s.today()), RealisedPnl: h.RealisedPnl})
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// deleteHolding removes the holding together with its transactions and lots.
func (s *handlers) deleteHolding(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	deleted := 0
	err = s.inTx(r.Context(), func(q *db.Queries) error {
		h, err := q.GetHolding(r.Context(), db.GetHoldingParams{ID: id, UserID: user})
		if err != nil {
			return err
		}
		txns, err := q.ListPosTxns(r.Context(), db.ListPosTxnsParams{UserID: user, AccountID: h.AccountID, InstrumentID: h.InstrumentID, SchemeCode: h.SchemeCode})
		if err != nil {
			return err
		}
		for _, t := range txns {
			if _, err := q.DeleteTxn(r.Context(), db.DeleteTxnParams{ID: t.ID, UserID: user}); err != nil {
				return err
			}
			deleted++
		}
		if err := q.DeletePosLots(r.Context(), db.DeletePosLotsParams{UserID: user, AccountID: h.AccountID, InstrumentID: h.InstrumentID, SchemeCode: h.SchemeCode}); err != nil {
			return err
		}
		_, err = q.DeleteHolding(r.Context(), db.DeleteHoldingParams{ID: id, UserID: user})
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true, "txnsDeleted": deleted})
}

type lotView struct {
	BuyDate      string           `json:"buyDate"`
	BuyTxnID     *int64           `json:"buyTxnId"`
	Qty          decimal.Decimal  `json:"qty"`
	CostPerUnit  decimal.Decimal  `json:"costPerUnit"`
	Cost         decimal.Decimal  `json:"cost"`
	Value        *decimal.Decimal `json:"value"`
	PnL          *decimal.Decimal `json:"pnl"`
	HoldingDays  int              `json:"holdingDays"`
	Term         string           `json:"term"` // short | long | slab
	LongTermFrom *string          `json:"longTermFrom"`
	Bonus        bool             `json:"bonus"`
}

func (s *handlers) holdingDetail(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	ctx := r.Context()
	h, err := s.Q.GetHolding(ctx, db.GetHoldingParams{ID: id, UserID: user})
	if err != nil {
		fail(w, err)
		return
	}
	hs, err := portfoliodb.LoadHoldings(ctx, s.Q, user, s.Cfg.Location)
	if err != nil {
		fail(w, err)
		return
	}
	var view *portfoliodb.HoldingView
	for i := range hs {
		if hs[i].ID == id {
			view = &hs[i]
		}
	}
	lots, err := s.Q.ListPosLots(ctx, db.ListPosLotsParams{UserID: user, AccountID: h.AccountID, InstrumentID: h.InstrumentID, SchemeCode: h.SchemeCode})
	if err != nil {
		fail(w, err)
		return
	}
	txns, err := s.Q.ListPosTxns(ctx, db.ListPosTxnsParams{UserID: user, AccountID: h.AccountID, InstrumentID: h.InstrumentID, SchemeCode: h.SchemeCode})
	if err != nil {
		fail(w, err)
		return
	}
	today := s.today()
	equity := view == nil || view.EquityTaxed
	lv := make([]lotView, 0, len(lots))
	for _, l := range lots {
		bd := portfoliodb.FromDate(l.BuyDate)
		v := lotView{BuyDate: bd.Format("2006-01-02"), BuyTxnID: l.BuyTxnID, Qty: l.QtyOpen, CostPerUnit: l.CostPerUnit,
			Cost: l.QtyOpen.Mul(l.CostPerUnit).Round(2), HoldingDays: int(today.Sub(bd).Hours() / 24),
			Term: portfolio.TaxTerm(bd, today, equity), Bonus: l.BuyTxnID == nil && l.CostPerUnit.IsZero()}
		if equity {
			ltf := portfolio.LongTermFrom(bd).Format("2006-01-02")
			v.LongTermFrom = &ltf
		}
		if view != nil && view.LTP != nil {
			val := l.QtyOpen.Mul(*view.LTP).Round(2)
			pnl := val.Sub(v.Cost)
			v.Value, v.PnL = &val, &pnl
		}
		lv = append(lv, v)
	}
	if txns == nil {
		txns = []db.PortfolioTxn{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"holding": view, "raw": h, "lots": lv, "txns": txns,
		"xirrHint": map[bool]string{true: portfoliodb.QuickXIRRHint, false: ""}[len(txns) == 0]})
}

var manualKinds = map[string]bool{"buy": true, "sell": true, "sip": true, "redeem": true, "dividend": true,
	"switch_in": true, "switch_out": true, "opening": true, "bonus": true}

type txnReq struct {
	AccountID    *int64           `json:"accountId"`
	InstrumentID *int64           `json:"instrumentId"`
	SchemeCode   *int32           `json:"schemeCode"`
	Kind         string           `json:"kind"`
	Date         string           `json:"date"`
	Qty          decimal.Decimal  `json:"qty"`
	Price        *decimal.Decimal `json:"price"`
	Amount       *decimal.Decimal `json:"amount"`
	Charges      *decimal.Decimal `json:"charges"`
	Note         *string          `json:"note"`
}

type txnFields struct {
	date    time.Time
	kind    string
	qty     decimal.Decimal
	price   *decimal.Decimal
	amount  *decimal.Decimal
	charges decimal.Decimal
	note    *string
}

func (s *handlers) validateTxn(req txnReq) (txnFields, error) {
	f := txnFields{kind: strings.ToLower(strings.TrimSpace(req.Kind)), qty: req.Qty, note: req.Note}
	if !manualKinds[f.kind] {
		return f, badRequest("kind must be one of buy, sell, sip, redeem, dividend, switch_in, switch_out, opening, bonus")
	}
	d, err := parseDay(req.Date)
	if err != nil {
		return f, err
	}
	if d.After(s.today()) {
		return f, badRequest("date cannot be in the future")
	}
	f.date = d
	if req.Charges != nil {
		if req.Charges.IsNegative() {
			return f, badRequest("charges cannot be negative")
		}
		f.charges = *req.Charges
	}
	if f.qty.IsNegative() || (req.Price != nil && req.Price.IsNegative()) || (req.Amount != nil && req.Amount.IsNegative()) {
		return f, badRequest("values cannot be negative")
	}
	switch f.kind {
	case "dividend":
		if req.Amount == nil || !req.Amount.IsPositive() {
			return f, badRequest("dividend needs amount")
		}
		f.amount = req.Amount
	case "bonus":
		if !f.qty.IsPositive() {
			return f, badRequest("qty must be > 0")
		}
		zero := decimal.Zero
		f.price, f.amount = &zero, &zero
	default:
		if !f.qty.IsPositive() {
			return f, badRequest("qty must be > 0")
		}
		switch {
		case req.Price != nil:
			p := *req.Price
			f.price = &p
		case req.Amount != nil && req.Amount.IsPositive():
			p := req.Amount.Div(f.qty).Round(6)
			f.price = &p
		default:
			return f, badRequest("give price (per unit) or amount")
		}
		a := f.qty.Mul(*f.price).Round(2)
		if req.Amount != nil && req.Price == nil {
			a = *req.Amount
		}
		f.amount = &a
	}
	if f.note != nil && len(*f.note) > 500 {
		return f, badRequest("note is too long")
	}
	return f, nil
}

// ensureNoSnapshot blocks dated transactions on a position that was added as a quick/import snapshot.
func ensureNoSnapshot(ctx context.Context, q *db.Queries, user uuid.UUID, p portfoliodb.Pos) error {
	h, err := q.GetHoldingByPos(ctx, db.GetHoldingByPosParams{UserID: user, AccountID: p.AccountID, InstrumentID: p.InstrumentID, SchemeCode: p.SchemeCode})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	txns, err := q.ListPosTxns(ctx, db.ListPosTxnsParams{UserID: user, AccountID: p.AccountID, InstrumentID: p.InstrumentID, SchemeCode: p.SchemeCode})
	if err != nil {
		return err
	}
	if len(txns) == 0 && h.Qty.IsPositive() {
		return &apiError{status: http.StatusConflict, code: "snapshot_holding",
			msg:   "This holding was added without dates (quick entry or holdings import). Delete it, or record its purchases as dated transactions in another account.",
			extra: map[string]any{"holdingId": h.ID}}
	}
	return nil
}

func (s *handlers) listTxns(w http.ResponseWriter, r *http.Request) {
	qp := r.URL.Query()
	p := db.ListTxnsParams{UserID: httpx.UserID(r), RowLimit: 500}
	if v, err := strconv.ParseInt(qp.Get("accountId"), 10, 64); err == nil {
		p.AccountID = &v
	}
	if v, err := strconv.ParseInt(qp.Get("instrumentId"), 10, 64); err == nil {
		p.InstrumentID = &v
	}
	if v, err := strconv.ParseInt(qp.Get("schemeCode"), 10, 32); err == nil {
		c := int32(v)
		p.SchemeCode = &c
	}
	if v := qp.Get("from"); v != "" {
		d, err := parseDay(v)
		if err != nil {
			fail(w, err)
			return
		}
		p.FromDate = portfoliodb.Date(d)
	}
	if v := qp.Get("to"); v != "" {
		d, err := parseDay(v)
		if err != nil {
			fail(w, err)
			return
		}
		p.ToDate = portfoliodb.Date(d)
	}
	if v, err := strconv.Atoi(qp.Get("limit")); err == nil && v > 0 && v <= 2000 {
		p.RowLimit = int32(v)
	}
	rows, err := s.Q.ListTxns(r.Context(), p)
	if err != nil {
		fail(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListTxnsRow{}
	}
	httpx.WriteJSON(w, http.StatusOK, rows)
}

func (s *handlers) createTxn(w http.ResponseWriter, r *http.Request) {
	var req txnReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	var txn db.PortfolioTxn
	var hold *db.Holding
	err := s.inTx(r.Context(), func(q *db.Queries) error {
		f, err := s.validateTxn(req)
		if err != nil {
			return err
		}
		if err := checkSecurity(r.Context(), q, req.InstrumentID, req.SchemeCode); err != nil {
			return err
		}
		accID, err := resolveAccount(r.Context(), q, user, req.AccountID)
		if err != nil {
			return err
		}
		pos := posOf(accID, req.InstrumentID, req.SchemeCode)
		if err := ensureNoSnapshot(r.Context(), q, user, pos); err != nil {
			return err
		}
		txn, err = q.InsertTxn(r.Context(), db.InsertTxnParams{UserID: user, AccountID: accID, InstrumentID: req.InstrumentID,
			SchemeCode: req.SchemeCode, TxnDate: portfoliodb.Date(f.date), Kind: f.kind, Qty: f.qty, Price: nullDec(f.price),
			Charges: f.charges, Amount: nullDec(f.amount), Source: "manual", Note: f.note})
		if err != nil {
			return err
		}
		hold, err = portfoliodb.RecomputePosition(r.Context(), q, user, pos, s.today())
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"txn": txn, "holding": hold})
}

func (s *handlers) updateTxn(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var req txnReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	var txn db.PortfolioTxn
	var hold *db.Holding
	err = s.inTx(r.Context(), func(q *db.Queries) error {
		old, err := q.GetTxn(r.Context(), db.GetTxnParams{ID: id, UserID: user})
		if err != nil {
			return err
		}
		f, err := s.validateTxn(req)
		if err != nil {
			return err
		}
		txn, err = q.UpdateTxn(r.Context(), db.UpdateTxnParams{ID: id, UserID: user, TxnDate: portfoliodb.Date(f.date), Kind: f.kind,
			Qty: f.qty, Price: nullDec(f.price), Charges: f.charges, Amount: nullDec(f.amount), Note: f.note})
		if err != nil {
			return err
		}
		hold, err = portfoliodb.RecomputePosition(r.Context(), q, user, posOf(old.AccountID, old.InstrumentID, old.SchemeCode), s.today())
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"txn": txn, "holding": hold})
}

func (s *handlers) deleteTxn(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	var hold *db.Holding
	err = s.inTx(r.Context(), func(q *db.Queries) error {
		old, err := q.GetTxn(r.Context(), db.GetTxnParams{ID: id, UserID: user})
		if err != nil {
			return err
		}
		if _, err := q.DeleteTxn(r.Context(), db.DeleteTxnParams{ID: id, UserID: user}); err != nil {
			return err
		}
		hold, err = portfoliodb.RecomputePosition(r.Context(), q, user, posOf(old.AccountID, old.InstrumentID, old.SchemeCode), s.today())
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true, "holding": hold})
}

type sipReq struct {
	AccountID  *int64          `json:"accountId"`
	SchemeCode int32           `json:"schemeCode"`
	Amount     decimal.Decimal `json:"amount"`
	Day        int             `json:"day"`
	StartDate  string          `json:"startDate"`
	EndDate    *string         `json:"endDate"`
	DryRun     bool            `json:"dryRun"`
}

func (s *handlers) sip(w http.ResponseWriter, r *http.Request) {
	var req sipReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	ctx := r.Context()
	start, err := parseDay(req.StartDate)
	if err != nil {
		fail(w, err)
		return
	}
	end := s.today()
	if req.EndDate != nil && *req.EndDate != "" {
		if end, err = parseDay(*req.EndDate); err != nil {
			fail(w, err)
			return
		}
		if end.After(s.today()) {
			end = s.today()
		}
	}
	if start.After(end) || end.Sub(start).Hours()/24 > 365*40 {
		fail(w, badRequest("startDate must be before endDate (max 40 years)"))
		return
	}
	scheme, err := s.Q.GetScheme(ctx, req.SchemeCode)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, badRequest("unknown schemeCode"))
		return
	} else if err != nil {
		fail(w, err)
		return
	}
	navs, backfilled, err := portfoliodb.SchemeNavs(ctx, s.Q, env.navSource, req.SchemeCode, start, end, scheme.LatestNavDate)
	if err != nil {
		fail(w, err)
		return
	}
	histEnd := end
	if scheme.LatestNavDate.Valid && portfoliodb.FromDate(scheme.LatestNavDate).Before(histEnd) {
		histEnd = portfoliodb.FromDate(scheme.LatestNavDate)
	}
	if len(navs) > 0 && navs[len(navs)-1].Date.After(histEnd) {
		histEnd = navs[len(navs)-1].Date
	}
	if !scheme.LatestNavDate.Valid && len(navs) > 0 {
		histEnd = navs[len(navs)-1].Date
	}
	inst, err := portfolio.GenerateSIP(req.Amount, req.Day, start, end, histEnd, navs)
	var nm *portfolio.ErrNavMissing
	if errors.As(err, &nm) {
		dates := make([]string, len(nm.Dates))
		for i, d := range nm.Dates {
			dates[i] = d.Format("2006-01-02")
		}
		fail(w, &apiError{status: http.StatusConflict, code: "nav_history_missing",
			msg:   fmt.Sprintf("NAV history is missing for %d SIP date(s). Run the amfi_nav backfill (cd jobs && uv run prebelljobs amfi_nav) and try again.", len(dates)),
			extra: map[string]any{"missingDates": dates, "backfillAttempted": env.navSource != nil}})
		return
	} else if err != nil {
		fail(w, badRequest("amount must be > 0 and day 1–31"))
		return
	}
	totalAmt, totalUnits := decimal.Zero, decimal.Zero
	for _, i := range inst {
		totalAmt = totalAmt.Add(i.Amount).Add(i.StampDuty)
		totalUnits = totalUnits.Add(i.Units)
	}
	resp := map[string]any{"instalments": inst, "count": len(inst), "invested": totalAmt, "units": totalUnits, "navBackfilled": backfilled}
	if req.DryRun {
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}
	if len(inst) == 0 {
		fail(w, badRequest("no SIP instalments fall in this date range"))
		return
	}
	var hold *db.Holding
	added := 0
	err = s.inTx(ctx, func(q *db.Queries) error {
		accID, err := resolveAccount(ctx, q, user, req.AccountID)
		if err != nil {
			return err
		}
		sc := req.SchemeCode
		pos := posOf(accID, nil, &sc)
		if err := ensureNoSnapshot(ctx, q, user, pos); err != nil {
			return err
		}
		for _, i := range inst {
			nav, amt, stamp := i.NAV, i.Amount, i.StampDuty
			ext := fmt.Sprintf("sip:%d:%s", sc, i.Scheduled.Format("2006-01-02"))
			note := "SIP " + i.Scheduled.Format("2 Jan 2006")
			n, err := q.InsertTxnIfNew(ctx, db.InsertTxnIfNewParams{UserID: user, AccountID: accID, SchemeCode: &sc,
				TxnDate: portfoliodb.Date(i.NavDate), Kind: "sip", Qty: i.Units, Price: nullDec(&nav), Charges: stamp,
				Amount: nullDec(&amt), Source: "sip_generator", ExternalID: &ext, Note: &note})
			if err != nil {
				return err
			}
			added += int(n)
		}
		hold, err = portfoliodb.RecomputePosition(ctx, q, user, pos, s.today())
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	resp["added"] = added
	resp["skippedExisting"] = len(inst) - added
	resp["holding"] = hold
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

var assetKinds = map[string]bool{"physical_gold": true, "physical_silver": true, "sgb": true, "fd": true, "ppf": true,
	"epf": true, "nps": true, "property": true, "cash": true, "other": true}

type assetReq struct {
	Kind     string           `json:"kind"`
	Label    string           `json:"label"`
	Qty      *decimal.Decimal `json:"qty"`
	Purity   *string          `json:"purity"`
	Invested *decimal.Decimal `json:"invested"`
	Value    *decimal.Decimal `json:"value"`
	AsOf     *string          `json:"asOf"`
	Meta     map[string]any   `json:"meta"`
}

func (s *handlers) validateAsset(req *assetReq) (db.CreateAssetParams, error) {
	p := db.CreateAssetParams{}
	req.Kind, req.Label = strings.TrimSpace(req.Kind), strings.TrimSpace(req.Label)
	if !assetKinds[req.Kind] {
		return p, badRequest("kind must be one of physical_gold, physical_silver, sgb, fd, ppf, epf, nps, property, cash, other")
	}
	if req.Label == "" || len(req.Label) > 100 {
		return p, badRequest("label is required")
	}
	for _, v := range []*decimal.Decimal{req.Qty, req.Invested, req.Value} {
		if v != nil && v.IsNegative() {
			return p, badRequest("values cannot be negative")
		}
	}
	switch req.Kind {
	case "physical_gold":
		if req.Purity == nil || *req.Purity == "" {
			pp := "999"
			req.Purity = &pp
		}
		if *req.Purity != "999" && *req.Purity != "995" && *req.Purity != "916" {
			return p, badRequest("purity must be 999, 995 or 916")
		}
		fallthrough
	case "physical_silver", "sgb":
		if req.Qty == nil || !req.Qty.IsPositive() {
			return p, badRequest("qty (grams, or SGB units) is required")
		}
	default:
		req.Purity = nil
		if req.Invested == nil && req.Value == nil {
			return p, badRequest("give invested and/or current value")
		}
	}
	if req.Kind == "physical_silver" || req.Kind == "sgb" {
		req.Purity = nil
	}
	asOf := s.today()
	if req.AsOf != nil && *req.AsOf != "" {
		d, err := parseDay(*req.AsOf)
		if err != nil {
			return p, err
		}
		asOf = d
	}
	if req.Meta == nil {
		req.Meta = map[string]any{}
	}
	meta, _ := json.Marshal(req.Meta)
	if len(meta) > 4000 {
		return p, badRequest("meta is too large")
	}
	return db.CreateAssetParams{Kind: req.Kind, Label: req.Label, Qty: nullDec(req.Qty), Purity: req.Purity,
		Invested: nullDec(req.Invested), Value: nullDec(req.Value), AsOf: portfoliodb.Date(asOf), Meta: meta}, nil
}

func (s *handlers) listAssets(w http.ResponseWriter, r *http.Request) {
	as, err := portfoliodb.LoadAssets(r.Context(), s.Q, httpx.UserID(r), s.Cfg.Location)
	if err != nil {
		fail(w, err)
		return
	}
	rates, dates, err := portfoliodb.MetalRates(r.Context(), s.Q)
	if err != nil {
		fail(w, err)
		return
	}
	if as == nil {
		as = []portfoliodb.AssetView{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"assets": as, "metalRatesPerGram": rates, "metalRateDates": dates})
}

func (s *handlers) createAsset(w http.ResponseWriter, r *http.Request) {
	var req assetReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	p, err := s.validateAsset(&req)
	if err != nil {
		fail(w, err)
		return
	}
	p.UserID = httpx.UserID(r)
	a, err := s.Q.CreateAsset(r.Context(), p)
	if err != nil {
		fail(w, err)
		return
	}
	rates, _, err := portfoliodb.MetalRates(r.Context(), s.Q)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, portfoliodb.ValueAsset(a, rates, s.today()))
}

func (s *handlers) updateAsset(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var req assetReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	p, err := s.validateAsset(&req)
	if err != nil {
		fail(w, err)
		return
	}
	a, err := s.Q.UpdateAsset(r.Context(), db.UpdateAssetParams{ID: id, UserID: httpx.UserID(r), Kind: p.Kind, Label: p.Label, Qty: p.Qty,
		Purity: p.Purity, Invested: p.Invested, Value: p.Value, AsOf: p.AsOf, Meta: p.Meta})
	if err != nil {
		fail(w, err)
		return
	}
	rates, _, err := portfoliodb.MetalRates(r.Context(), s.Q)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, portfoliodb.ValueAsset(a, rates, s.today()))
}

func (s *handlers) deleteAsset(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	n, err := s.Q.DeleteAsset(r.Context(), db.DeleteAssetParams{ID: id, UserID: httpx.UserID(r)})
	if err != nil {
		fail(w, err)
		return
	}
	if n == 0 {
		fail(w, notFound("asset"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *handlers) overview(w http.ResponseWriter, r *http.Request) {
	ov, err := portfoliodb.BuildOverview(r.Context(), s.Q, httpx.UserID(r), s.Cfg.Location)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ov)
}

func logErr(area string, err error) { slog.Error("phase2 "+area, "err", err) }
