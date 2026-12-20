package portfolio

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	"prebell/api/internal/portfolio"
	"prebell/api/internal/portfoliodb"
)

var fileSources = map[string][]string{
	"cas_pdf":     {".pdf"},
	"csv_zerodha": {".csv", ".xlsx", ".xls"},
	"csv_groww":   {".csv", ".xlsx", ".xls"},
	"csv_upstox":  {".csv", ".xlsx", ".xls"},
	"csv_angel":   {".csv", ".xlsx", ".xls"},
}

const maxUpload = 20 << 20

type importView struct {
	ID           int64              `json:"id"`
	Source       string             `json:"source"`
	Status       string             `json:"status"`
	FileName     *string            `json:"fileName"`
	AccountLabel *string            `json:"accountLabel"`
	Error        *string            `json:"error"`
	Summary      json.RawMessage    `json:"summary"`
	Preview      *portfolio.Preview `json:"preview"`
	CreatedAt    time.Time          `json:"createdAt"`
	UpdatedAt    time.Time          `json:"updatedAt"`
}

func (s *handlers) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		fail(w, badRequest("upload must be multipart/form-data and at most 20 MB"))
		return
	}
	defer r.MultipartForm.RemoveAll()
	source := r.FormValue("source")
	exts, ok := fileSources[source]
	if !ok {
		fail(w, badRequest("source must be one of cas_pdf, csv_zerodha, csv_groww, csv_upstox, csv_angel"))
		return
	}
	password := r.FormValue("password") // CAS only; kept in memory for this request's parser run
	label := strings.TrimSpace(r.FormValue("accountLabel"))
	if len(label) > 80 {
		fail(w, badRequest("accountLabel is too long"))
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		fail(w, badRequest("file is required"))
		return
	}
	defer f.Close()
	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	allowed := false
	for _, e := range exts {
		allowed = allowed || e == ext
	}
	if !allowed {
		fail(w, badRequest(fmt.Sprintf("%s needs a %s file", source, strings.Join(exts, " / "))))
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, maxUpload+1))
	if err != nil || len(data) == 0 || len(data) > maxUpload {
		fail(w, badRequest("file is empty or larger than 20 MB"))
		return
	}
	if ext == ".pdf" && !strings.HasPrefix(string(data[:min(len(data), 1024)]), "%PDF") && !strings.Contains(string(data[:min(len(data), 1024)]), "%PDF") {
		fail(w, badRequest("that file is not a PDF"))
		return
	}
	rnd := make([]byte, 16)
	_, _ = rand.Read(rnd)
	rel := "uploads/" + hex.EncodeToString(rnd) + ext
	abs := filepath.Join(env.varDir, rel)
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		fail(w, err)
		return
	}
	if err := os.WriteFile(abs, data, 0o600); err != nil {
		fail(w, err)
		return
	}
	name := filepath.Base(hdr.Filename)
	if len(name) > 120 {
		name = name[:120]
	}
	var labelPtr *string
	if label != "" {
		labelPtr = &label
	}
	user := httpx.UserID(r)
	job, err := s.Q.CreateImportJob(r.Context(), db.CreateImportJobParams{UserID: user, Source: source, StoragePath: &rel,
		FileName: &name, AccountLabel: labelPtr})
	if err != nil {
		_ = os.Remove(abs)
		fail(w, err)
		return
	}
	if source != "cas_pdf" {
		password = ""
	}
	// Parse in the background; the web app polls GET /imports/{id}.
	go s.runParser(user, job.ID, password)
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"id": job.ID, "status": "parsing"})
}

func (s *handlers) runParser(user uuid.UUID, jobID int64, password string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	runErr := env.runner.Run(ctx, jobID, password)
	password = ""
	if !env.runner.Sync() {
		if runErr != nil {
			msg := "Could not start the import parser"
			_ = s.Q.SetImportStatus(ctx, db.SetImportStatusParams{ID: jobID, UserID: user, Status: "failed", Error: &msg})
		}
		return
	}
	job, err := s.Q.GetImportJob(ctx, db.GetImportJobParams{ID: jobID, UserID: user})
	if err != nil {
		logErr("import load", err)
		return
	}
	switch job.Status {
	case "preview_ready":
		if p, err := s.markedPreview(ctx, s.Q, user, job, nil); err == nil {
			b, _ := json.Marshal(p)
			_ = s.Q.SetImportPreview(ctx, db.SetImportPreviewParams{ID: jobID, UserID: user, Preview: b})
		} else {
			logErr("import mark", err)
		}
	case "uploaded", "parsing":
		// parser died before recording an outcome
		msg := "The import parser did not finish. Please try again."
		if runErr != nil {
			logErr("import parser", runErr)
		}
		_ = s.Q.SetImportStatus(ctx, db.SetImportStatusParams{ID: jobID, UserID: user, Status: "failed", Error: &msg})
	}
	if job.Status == "failed" {
		s.removeUpload(job.StoragePath)
	}
}

func (s *handlers) removeUpload(rel *string) {
	if rel == nil || *rel == "" {
		return
	}
	abs := filepath.Join(env.varDir, filepath.Clean(*rel))
	if !strings.HasPrefix(abs, filepath.Join(env.varDir, "uploads")+string(os.PathSeparator)) {
		return
	}
	if err := os.Remove(abs); err != nil && !errors.Is(err, os.ErrNotExist) {
		logErr("remove upload", err)
	}
}

// markedPreview loads the parser's preview, applies the funds the user picked for name-matched rows
// (picks: rowId -> scheme code; commit only) and marks each row against the user's current positions.
func (s *handlers) markedPreview(ctx context.Context, q *db.Queries, user uuid.UUID, job db.ImportJob, picks map[string]int32) (*portfolio.Preview, error) {
	var p portfolio.Preview
	if len(job.Preview) == 0 {
		return nil, errors.New("no preview")
	}
	if err := json.Unmarshal(job.Preview, &p); err != nil {
		return nil, fmt.Errorf("preview json: %w", err)
	}
	if len(picks) > 0 {
		names := map[int32]string{}
		for _, code := range picks {
			if _, done := names[code]; done {
				continue
			}
			sc, err := q.GetScheme(ctx, code)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, badRequest(fmt.Sprintf("unknown scheme code %d", code))
			}
			if err != nil {
				return nil, err
			}
			names[code] = sc.Name
		}
		portfolio.ApplySchemePicks(&p, picks, names)
	}
	in := portfolio.MarkInput{AccountIDs: map[string]int64{}, Holdings: map[portfolio.PosKey]portfolio.ExistingPos{},
		KnownTxnIDs: map[int64]map[string]bool{}, HoldingNames: map[int64]string{}}
	for i := range p.Accounts {
		a := &p.Accounts[i]
		a.ExistingAccountID = nil
		acc, err := findImportAccount(ctx, q, user, *a)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		id := acc.ID
		a.ExistingAccountID = &id
		in.AccountIDs[a.Key] = id
		hs, err := q.ListAccountHoldings(ctx, db.ListAccountHoldingsParams{UserID: user, AccountID: id})
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			k := portfolio.PosKey{AccountID: id}
			if h.InstrumentID != nil {
				k.InstrumentID = *h.InstrumentID
			}
			if h.SchemeCode != nil {
				k.SchemeCode = *h.SchemeCode
			}
			in.Holdings[k] = portfolio.ExistingPos{HoldingID: h.ID, Qty: h.Qty, AvgCost: h.AvgCost, EntryMode: h.EntryMode, TxnCount: int(h.TxnCount)}
			in.HoldingNames[h.ID] = h.Name
		}
		ids, err := q.ListAccountExternalIDs(ctx, db.ListAccountExternalIDsParams{UserID: user, AccountID: id})
		if err != nil {
			return nil, err
		}
		known := map[string]bool{}
		for _, e := range ids {
			known[e] = true
		}
		in.KnownTxnIDs[id] = known
	}
	portfolio.MarkPreview(&p, in)
	return &p, nil
}

// findImportAccount matches a preview account to an existing one: same provider + label, else same
// provider + masked reference (e.g. the same demat account after the user renamed it).
func findImportAccount(ctx context.Context, q *db.Queries, user uuid.UUID, a portfolio.PreviewAccount) (db.Account, error) {
	acc, err := q.FindAccount(ctx, db.FindAccountParams{UserID: user, Provider: a.Provider, Label: a.Label})
	if err == nil || !errors.Is(err, pgx.ErrNoRows) || a.ExternalRefMasked == nil {
		return acc, err
	}
	return q.FindAccountByRef(ctx, db.FindAccountByRefParams{UserID: user, Provider: a.Provider, ExternalRefMasked: a.ExternalRefMasked})
}

func jobView(j db.ImportJob, p *portfolio.Preview) importView {
	v := importView{ID: j.ID, Source: j.Source, Status: j.Status, FileName: j.FileName, AccountLabel: j.AccountLabel,
		Error: j.Error, Preview: p, CreatedAt: j.CreatedAt.Time, UpdatedAt: j.UpdatedAt.Time}
	if len(j.Summary) > 0 {
		v.Summary = j.Summary
	}
	return v
}

func (s *handlers) listImports(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Q.ListImportJobs(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListImportJobsRow{}
	}
	httpx.WriteJSON(w, http.StatusOK, rows)
}

func (s *handlers) getImport(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	j, err := s.Q.GetImportJob(r.Context(), db.GetImportJobParams{ID: id, UserID: user})
	if err != nil {
		fail(w, err)
		return
	}
	var p *portfolio.Preview
	if j.Status == "preview_ready" {
		if p, err = s.markedPreview(r.Context(), s.Q, user, j, nil); err != nil {
			fail(w, err)
			return
		}
	} else if len(j.Preview) > 0 && j.Status == "committed" {
		var pp portfolio.Preview
		if json.Unmarshal(j.Preview, &pp) == nil {
			p = &pp
		}
	}
	httpx.WriteJSON(w, http.StatusOK, jobView(j, p))
}

type commitReq struct {
	Overrides     map[string]decimal.Decimal `json:"overrides"` // rowId -> avg cost (holdings-only rows)
	SkipRows      []string                   `json:"skipRows"`
	RemoveMissing bool                       `json:"removeMissing"` // delete holdings the file no longer lists
	// Schemes: rowId -> AMFI scheme code the user picked for a fund the statement names without an ISIN
	// (rows in "review", or to correct a name match).
	Schemes map[string]int32 `json:"schemes"`
}

type commitIssue struct {
	RowID  string `json:"rowId"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type commitSummary struct {
	AccountsCreated int           `json:"accountsCreated"`
	HoldingsAdded   int           `json:"holdingsAdded"`
	HoldingsUpdated int           `json:"holdingsUpdated"`
	HoldingsRemoved int           `json:"holdingsRemoved"`
	TxnsAdded       int           `json:"txnsAdded"`
	Duplicates      int           `json:"duplicates"`
	Unmatched       int           `json:"unmatched"`
	NeedsReview     int           `json:"needsReview"` // fund rows left without a picked scheme
	Skipped         []commitIssue `json:"skipped"`
}

var txnSourceOf = map[string]string{"cas_pdf": "cas_pdf", "broker_angel": "broker"}

func (s *handlers) commitImport(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var req commitReq
	if r.ContentLength != 0 {
		if err := decodeBody(r, &req); err != nil {
			fail(w, err)
			return
		}
	}
	user := httpx.UserID(r)
	ctx := r.Context()
	today := s.today()
	sum := commitSummary{Skipped: []commitIssue{}}
	var storage *string
	err = s.inTx(ctx, func(q *db.Queries) error {
		job, err := q.LockImportJob(ctx, db.LockImportJobParams{ID: id, UserID: user})
		if err != nil {
			return err
		}
		if job.Status != "preview_ready" {
			return conflict("bad_status", "this import is "+job.Status+", not ready to commit")
		}
		storage = job.StoragePath
		p, err := s.markedPreview(ctx, q, user, job, req.Schemes)
		if err != nil {
			return err
		}
		skip := map[string]bool{}
		for _, rid := range req.SkipRows {
			skip[rid] = true
		}
		asOf := today
		if p.StatementDate != nil {
			if d, err := time.Parse("2006-01-02", *p.StatementDate); err == nil && !d.After(today) {
				asOf = d
			}
		}
		txnSource := txnSourceOf[job.Source]
		if txnSource == "" {
			txnSource = "csv"
		}

		// accounts
		accIDs := map[string]int64{}
		for _, a := range p.Accounts {
			if a.ExistingAccountID != nil {
				accIDs[a.Key] = *a.ExistingAccountID
				continue
			}
			used := false
			for _, row := range p.Rows {
				if row.AccountKey == a.Key && (row.Status == "new" || row.Status == "changed") && !skip[row.RowID] {
					used = true
				}
			}
			if !used {
				continue
			}
			kind := a.Kind
			if !accountKinds[kind] {
				kind = "demat"
			}
			acc, err := q.CreateAccount(ctx, db.CreateAccountParams{UserID: user, Kind: kind, Provider: a.Provider,
				Label: a.Label, ExternalRefMasked: a.ExternalRefMasked})
			if err != nil {
				return err
			}
			accIDs[a.Key] = acc.ID
			sum.AccountsCreated++
		}

		for _, row := range p.Rows {
			switch {
			case row.Status == "unmatched":
				sum.Unmatched++
				continue
			case row.Status == "review":
				sum.NeedsReview++
				sum.Skipped = append(sum.Skipped, commitIssue{row.RowID, row.Name, "no fund picked"})
				continue
			case row.Status == "duplicate":
				sum.Duplicates++
				continue
			case skip[row.RowID]:
				sum.Skipped = append(sum.Skipped, commitIssue{row.RowID, row.Name, "skipped by you"})
				continue
			}
			accID, ok := accIDs[row.AccountKey]
			if !ok {
				sum.Skipped = append(sum.Skipped, commitIssue{row.RowID, row.Name, "unknown account"})
				continue
			}
			pos := posOf(accID, row.InstrumentID, nil)
			if row.InstrumentID == nil {
				pos = posOf(accID, nil, row.SchemeCode)
			}
			if row.Mode == "txns" {
				n, issue, err := s.commitTxnRow(ctx, q, user, job.ID, txnSource, pos, row, today)
				if err != nil {
					return err
				}
				if issue != "" {
					sum.Skipped = append(sum.Skipped, commitIssue{row.RowID, row.Name, issue})
					continue
				}
				sum.TxnsAdded += n
				if row.Existing == nil {
					sum.HoldingsAdded++
				} else {
					sum.HoldingsUpdated++
				}
				continue
			}
			// holdings-only row
			if row.Existing != nil && row.Existing.TxnCount > 0 {
				sum.Skipped = append(sum.Skipped, commitIssue{row.RowID, row.Name, "has dated transactions in this account; quantity differs"})
				continue
			}
			var ov *decimal.Decimal
			if v, ok := req.Overrides[row.RowID]; ok {
				vv := v
				ov = &vv
			}
			avg := portfolio.ImportAvgCost(row, ov)
			qty := row.Qty
			rowAsOf := asOf
			if row.InstrumentID != nil {
				cas, err := portfoliodb.CorpActions(ctx, q, row.InstrumentID, today)
				if err != nil {
					return err
				}
				qty, avg, rowAsOf = portfoliodb.AdjustSnapshotForActions(qty, avg, asOf, cas)
			}
			if row.Existing != nil {
				if qty.IsZero() {
					if _, err := q.DeleteHolding(ctx, db.DeleteHoldingParams{ID: row.Existing.HoldingID, UserID: user}); err != nil {
						return err
					}
					sum.HoldingsRemoved++
					continue
				}
				if _, err := q.UpdateHolding(ctx, db.UpdateHoldingParams{ID: row.Existing.HoldingID, UserID: user, Qty: qty, AvgCost: avg,
					EntryMode: "import", AsOf: portfoliodb.Date(rowAsOf)}); err != nil {
					return err
				}
				sum.HoldingsUpdated++
				continue
			}
			if qty.IsZero() {
				continue
			}
			if _, err := q.InsertHolding(ctx, db.InsertHoldingParams{UserID: user, AccountID: accID, InstrumentID: pos.InstrumentID,
				SchemeCode: pos.SchemeCode, Qty: qty, AvgCost: avg, EntryMode: "import", AsOf: portfoliodb.Date(rowAsOf)}); err != nil {
				return err
			}
			sum.HoldingsAdded++
		}

		if req.RemoveMissing {
			for _, m := range p.Missing {
				n, err := q.DeleteHolding(ctx, db.DeleteHoldingParams{ID: m.HoldingID, UserID: user})
				if err != nil {
					return err
				}
				sum.HoldingsRemoved += int(n)
			}
		}
		b, _ := json.Marshal(sum)
		return q.SetImportCommitted(ctx, db.SetImportCommittedParams{ID: id, UserID: user, Summary: b})
	})
	if err != nil {
		fail(w, err)
		return
	}
	s.removeUpload(storage)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "status": "committed", "summary": sum})
}

// commitTxnRow inserts a row's new dated transactions and recomputes the position. A sequence that
// does not replay cleanly (e.g. oversell because the statement is partial) is skipped, not committed.
func (s *handlers) commitTxnRow(ctx context.Context, q *db.Queries, user uuid.UUID, jobID int64, source string,
	pos portfoliodb.Pos, row portfolio.PreviewRow, today time.Time) (int, string, error) {
	if row.Existing != nil && row.Existing.TxnCount == 0 && row.Existing.Qty.IsPositive() {
		// replace a quick/holdings snapshot by the full dated history
		if _, err := q.DeleteHolding(ctx, db.DeleteHoldingParams{ID: row.Existing.HoldingID, UserID: user}); err != nil {
			return 0, "", err
		}
	}
	existing, err := q.ListPosTxns(ctx, db.ListPosTxnsParams{UserID: user, AccountID: pos.AccountID, InstrumentID: pos.InstrumentID, SchemeCode: pos.SchemeCode})
	if err != nil {
		return 0, "", err
	}
	known := map[string]bool{}
	all := make([]portfolio.Txn, 0, len(existing)+len(row.Txns))
	for _, t := range existing {
		if t.ExternalID != nil {
			known[*t.ExternalID] = true
		}
		all = append(all, portfoliodb.TxnFromRow(t))
	}
	type ins struct {
		p db.InsertTxnIfNewParams
	}
	var toInsert []ins
	for i, t := range row.Txns {
		if known[t.ExternalID] || t.ExternalID == "" {
			continue
		}
		d, err := time.Parse("2006-01-02", t.Date)
		if err != nil || d.After(today) {
			return 0, "bad transaction date " + t.Date, nil
		}
		kind := t.Kind
		if !manualKinds[kind] {
			continue
		}
		qty := t.Qty.Abs()
		charges := decimal.Zero
		price := t.Price
		amount := t.Amount
		if price != nil && amount != nil && portfolio.BuyKinds[kind] {
			gross := qty.Mul(*price).Round(2)
			if amount.GreaterThan(gross) {
				charges = amount.Sub(gross) // stamp duty folded into the purchase amount
			}
			amount = &gross
		}
		ext := t.ExternalID
		toInsert = append(toInsert, ins{db.InsertTxnIfNewParams{UserID: user, AccountID: pos.AccountID, InstrumentID: pos.InstrumentID,
			SchemeCode: pos.SchemeCode, TxnDate: portfoliodb.Date(d), Kind: kind, Qty: qty, Price: nullDec(price), Charges: charges,
			Amount: nullDec(amount), Source: source, ImportJobID: &jobID, ExternalID: &ext}})
		all = append(all, portfolio.Txn{ID: int64(1<<40 + i), Date: d, Kind: kind, Qty: qty, Price: price, Amount: amount, Charges: charges})
	}
	cas, err := portfoliodb.CorpActions(ctx, q, pos.InstrumentID, today)
	if err != nil {
		return 0, "", err
	}
	if _, err := portfolio.Recompute(all, cas); err != nil {
		return 0, "transactions don't add up (" + err.Error() + ")", nil
	}
	n := 0
	for _, t := range toInsert {
		c, err := q.InsertTxnIfNew(ctx, t.p)
		if err != nil {
			return 0, "", err
		}
		n += int(c)
	}
	if _, err := portfoliodb.RecomputePosition(ctx, q, user, pos, today); err != nil {
		return 0, "", err
	}
	return n, "", nil
}

func (s *handlers) cancelImport(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	var storage *string
	err = s.inTx(r.Context(), func(q *db.Queries) error {
		job, err := q.LockImportJob(r.Context(), db.LockImportJobParams{ID: id, UserID: user})
		if err != nil {
			return err
		}
		if job.Status == "committed" || job.Status == "cancelled" {
			return conflict("bad_status", "this import is already "+job.Status)
		}
		storage = job.StoragePath
		return q.SetImportCancelled(r.Context(), db.SetImportCancelledParams{ID: id, UserID: user})
	})
	if err != nil {
		fail(w, err)
		return
	}
	s.removeUpload(storage)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "status": "cancelled"})
}
