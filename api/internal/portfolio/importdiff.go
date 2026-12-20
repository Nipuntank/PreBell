package portfolio

import (
	"sort"

	"github.com/shopspring/decimal"
)

// Preview is the import_job.preview document. The Python parser writes everything except the
// status/existing fields, which Go fills in (MarkPreview) before showing it and again at commit time.
type Preview struct {
	Version       int              `json:"version"`
	Source        string           `json:"source"`
	FileType      string           `json:"fileType"`
	StatementDate *string          `json:"statementDate"`
	Accounts      []PreviewAccount `json:"accounts"`
	Rows          []PreviewRow     `json:"rows"`
	Warnings      []string         `json:"warnings"`
	Counts        map[string]int   `json:"counts,omitempty"`
	Missing       []MissingRow     `json:"missing,omitempty"` // held in the account but absent from this file
}

type PreviewAccount struct {
	Key               string  `json:"key"`
	Kind              string  `json:"kind"`
	Provider          string  `json:"provider"`
	Label             string  `json:"label"`
	ExternalRefMasked *string `json:"externalRefMasked"`
	ExistingAccountID *int64  `json:"existingAccountId,omitempty"`
}

type PreviewTxn struct {
	Date       string           `json:"date"`
	Kind       string           `json:"kind"`
	Qty        decimal.Decimal  `json:"qty"`
	Price      *decimal.Decimal `json:"price"`
	Amount     *decimal.Decimal `json:"amount"`
	ExternalID string           `json:"externalId"`
}

type PreviewRow struct {
	RowID        string           `json:"rowId"`
	AccountKey   string           `json:"accountKey"`
	AssetType    string           `json:"assetType"` // equity | mf
	ISIN         *string          `json:"isin"`
	Symbol       *string          `json:"symbol"`
	Name         string           `json:"name"`
	InstrumentID *int64           `json:"instrumentId"`
	SchemeCode   *int32           `json:"schemeCode"`
	Qty          decimal.Decimal  `json:"qty"`
	AvgCost      *decimal.Decimal `json:"avgCost"`
	CostTotal    *decimal.Decimal `json:"costTotal"`
	Price        *decimal.Decimal `json:"price"`
	Value        *decimal.Decimal `json:"value"`
	Txns         []PreviewTxn     `json:"txns"`
	TxnsComplete bool             `json:"txnsComplete"`

	// Mutual funds named without ISIN / AMFI code (e.g. Groww's MF statement): the parser matches the
	// name against mf_scheme. SchemeName/MatchScore describe the match, Candidates (top 3) feed the
	// preview's fund picker. AMC / Category are the statement's own columns.
	AMC        *string           `json:"amc,omitempty"`
	Category   *string           `json:"category,omitempty"`
	SchemeName *string           `json:"schemeName,omitempty"`
	MatchScore *float64          `json:"matchScore,omitempty"`
	Candidates []SchemeCandidate `json:"candidates,omitempty"`
	Picked     bool              `json:"picked,omitempty"` // scheme chosen by the user at commit

	// Filled by Go
	Status      string       `json:"status,omitempty"` // new | changed | duplicate | review | unmatched
	Mode        string       `json:"mode,omitempty"`   // txns | holding
	NewTxns     int          `json:"newTxns,omitempty"`
	CostUnknown bool         `json:"costUnknown,omitempty"`
	Existing    *ExistingPos `json:"existing,omitempty"`
	Note        string       `json:"note,omitempty"`
}

// SchemeCandidate is one mf_scheme row offered for a fund matched by name.
type SchemeCandidate struct {
	SchemeCode int32            `json:"schemeCode"`
	Name       string           `json:"name"`
	AMC        *string          `json:"amc"`
	Category   *string          `json:"category"`
	Plan       *string          `json:"plan"`
	OptionType *string          `json:"optionType"`
	Nav        *decimal.Decimal `json:"nav"`
	Score      float64          `json:"score"`
}

type ExistingPos struct {
	HoldingID int64           `json:"holdingId"`
	Qty       decimal.Decimal `json:"qty"`
	AvgCost   decimal.Decimal `json:"avgCost"`
	EntryMode string          `json:"entryMode"`
	TxnCount  int             `json:"txnCount"`
}

type MissingRow struct {
	HoldingID  int64           `json:"holdingId"`
	AccountKey string          `json:"accountKey"`
	Name       string          `json:"name"`
	Qty        decimal.Decimal `json:"qty"`
}

// PosKey identifies a position within an account.
type PosKey struct {
	AccountID    int64
	InstrumentID int64
	SchemeCode   int32
}

func (r PreviewRow) Matched() bool { return r.InstrumentID != nil || r.SchemeCode != nil }

// PosKeyFor builds the position key of a row in a resolved account.
func (r PreviewRow) PosKeyFor(accountID int64) PosKey {
	k := PosKey{AccountID: accountID}
	if r.InstrumentID != nil {
		k.InstrumentID = *r.InstrumentID
	} else if r.SchemeCode != nil {
		k.SchemeCode = *r.SchemeCode
	}
	return k
}

// MarkInput is what the DB says about the user's existing positions.
type MarkInput struct {
	AccountIDs   map[string]int64          // preview account key -> existing account id (absent = new account)
	Holdings     map[PosKey]ExistingPos    // existing holdings in those accounts
	KnownTxnIDs  map[int64]map[string]bool // account id -> external ids already imported
	HoldingNames map[int64]string          // holding id -> display name (for Missing)
}

var qtyTol = decimal.RequireFromString("0.0001")
var costTol = decimal.RequireFromString("0.01")

// MarkPreview sets status/mode on each row: duplicate rows are skipped at commit; changed rows update
// the holding; new rows create it; unmatched rows (ISIN not in our instrument/scheme master) are skipped;
// review rows (a fund named without ISIN, several schemes close) are skipped until the user picks one.
// Rows are deduplicated by ISIN (i.e. instrument/scheme) + account.
func MarkPreview(p *Preview, in MarkInput) {
	counts := map[string]int{}
	seen := map[PosKey]bool{}
	for i := range p.Rows {
		r := &p.Rows[i]
		r.Status, r.Mode, r.NewTxns, r.Existing, r.Note, r.CostUnknown = "", "", 0, nil, "", false
		if !r.Matched() && len(r.Candidates) > 0 {
			rememberPick(r, in)
		}
		if !r.Matched() {
			if len(r.Candidates) > 0 {
				r.Status = "review"
				r.Note = "Not sure which fund this is — pick it below, or the row is skipped"
			} else {
				r.Status = "unmatched"
				r.Note = "Not found in the instrument / fund master — skipped"
			}
			counts[r.Status]++
			continue
		}
		accID, accExists := in.AccountIDs[r.AccountKey]
		var ex *ExistingPos
		var key PosKey
		if accExists {
			key = r.PosKeyFor(accID)
			if e, ok := in.Holdings[key]; ok {
				ee := e
				ex = &ee
			}
			seen[key] = true
		}
		r.Existing = ex

		useTxns := r.TxnsComplete && len(r.Txns) > 0
		if useTxns {
			r.Mode = "txns"
			known := map[string]bool{}
			if accExists {
				known = in.KnownTxnIDs[accID]
			}
			for _, t := range r.Txns {
				if !known[t.ExternalID] {
					r.NewTxns++
				}
			}
			switch {
			case ex == nil:
				r.Status = "new"
			case r.NewTxns == 0 && ex.Qty.Sub(r.Qty).Abs().LessThanOrEqual(qtyTol):
				r.Status = "duplicate"
			default:
				r.Status = "changed"
			}
			counts[r.Status]++
			continue
		}

		r.Mode = "holding"
		if r.AvgCost == nil {
			r.CostUnknown = true
		}
		switch {
		case ex == nil:
			r.Status = "new"
			if r.Qty.IsZero() {
				r.Status = "duplicate"
				r.Note = "Zero balance — nothing to add"
			}
		case ex.TxnCount > 0:
			// Position is driven by dated transactions; a holdings-only row can't overwrite it.
			if ex.Qty.Sub(r.Qty).Abs().LessThanOrEqual(qtyTol) {
				r.Status = "duplicate"
			} else {
				r.Status = "changed"
				r.Note = "Has transactions in this account — quantity differs; review the transactions instead (row will be skipped)"
			}
		case ex.Qty.Sub(r.Qty).Abs().LessThanOrEqual(qtyTol) &&
			(r.AvgCost == nil || ex.AvgCost.Sub(*r.AvgCost).Abs().LessThanOrEqual(costTol)):
			r.Status = "duplicate"
		default:
			r.Status = "changed"
		}
		counts[r.Status]++
	}

	// Holdings in the imported accounts that the file no longer lists (sold since the last import).
	p.Missing = nil
	for key, e := range in.Holdings {
		if seen[key] || e.Qty.IsZero() || e.TxnCount > 0 {
			continue
		}
		accKey := ""
		for k, id := range in.AccountIDs {
			if id == key.AccountID {
				accKey = k
			}
		}
		if accKey == "" {
			continue
		}
		p.Missing = append(p.Missing, MissingRow{HoldingID: e.HoldingID, AccountKey: accKey, Name: in.HoldingNames[e.HoldingID], Qty: e.Qty})
	}
	sort.Slice(p.Missing, func(i, j int) bool { return p.Missing[i].HoldingID < p.Missing[j].HoldingID })
	counts["missing"] = len(p.Missing)
	p.Counts = counts
}

// rememberPick resolves a fund row that needs review when exactly one of its candidates is already held
// in the row's account — the scheme the user picked when importing this statement before. Without it a
// re-import would list that holding as "missing" from the file.
func rememberPick(r *PreviewRow, in MarkInput) {
	accID, ok := in.AccountIDs[r.AccountKey]
	if !ok || r.AssetType != "mf" || r.InstrumentID != nil {
		return
	}
	var held *SchemeCandidate
	for i := range r.Candidates {
		c := &r.Candidates[i]
		if _, ok := in.Holdings[PosKey{AccountID: accID, SchemeCode: c.SchemeCode}]; ok {
			if held != nil && held.SchemeCode != c.SchemeCode {
				return
			}
			held = c
		}
	}
	if held == nil {
		return
	}
	code, name := held.SchemeCode, held.Name
	r.SchemeCode, r.SchemeName, r.Picked = &code, &name, true
}

// ApplySchemePicks sets the fund the user chose for name-matched rows (rowId -> scheme). Only fund rows
// (assetType mf, no instrument) take a pick; names maps each valid scheme code to its master name, and a
// code not in it is ignored. Returns the row ids whose pick was applied.
func ApplySchemePicks(p *Preview, picks map[string]int32, names map[int32]string) []string {
	var applied []string
	for i := range p.Rows {
		r := &p.Rows[i]
		code, ok := picks[r.RowID]
		if !ok || r.AssetType != "mf" || r.InstrumentID != nil {
			continue
		}
		name, ok := names[code]
		if !ok {
			continue
		}
		c, n := code, name
		r.SchemeCode, r.SchemeName, r.Picked, r.MatchScore = &c, &n, true, nil
		applied = append(applied, r.RowID)
	}
	return applied
}

// ImportAvgCost picks the average cost for a holdings-only import row: user override, then the file's
// cost, then the existing holding's cost, then the statement price (cost unknown — user should edit).
func ImportAvgCost(r PreviewRow, override *decimal.Decimal) decimal.Decimal {
	switch {
	case override != nil && !override.IsNegative():
		return *override
	case r.AvgCost != nil:
		return *r.AvgCost
	case r.CostTotal != nil && r.Qty.IsPositive():
		return r.CostTotal.Div(r.Qty).Round(unitScale)
	case r.Existing != nil && r.Existing.AvgCost.IsPositive():
		return r.Existing.AvgCost
	case r.Price != nil:
		return *r.Price
	case r.Value != nil && r.Qty.IsPositive():
		return r.Value.Div(r.Qty).Round(unitScale)
	}
	return decimal.Zero
}
