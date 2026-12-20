package broker

import (
	"fmt"
	"strings"
	"time"

	"prebell/api/internal/portfolio"
)

// Match resolves a broker row to our masters: instrument (by ISIN, then NSE symbol) or MF scheme (by ISIN).
type Match struct {
	InstrumentID *int64
	SchemeCode   *int32
	Name         string
}

type Lookup func(isin, symbol string) Match

// HoldingsToPreview converts broker holdings into the same preview document the file importers produce,
// so the user reviews and commits a broker sync exactly like a CSV import.
func HoldingsToPreview(source, provider, label string, hs []Holding, lookup Lookup, asOf time.Time) portfolio.Preview {
	key := provider + ":main"
	p := portfolio.Preview{
		Version:  1,
		Source:   source,
		FileType: "BROKER",
		Accounts: []portfolio.PreviewAccount{{Key: key, Kind: "demat", Provider: provider, Label: label}},
		Warnings: []string{},
	}
	d := asOf.Format("2006-01-02")
	p.StatementDate = &d
	for i, h := range hs {
		m := lookup(h.ISIN, h.Symbol)
		name := m.Name
		if name == "" {
			name = h.Symbol
		}
		r := portfolio.PreviewRow{
			RowID:        fmt.Sprintf("r%d", i+1),
			AccountKey:   key,
			AssetType:    "equity",
			Name:         name,
			InstrumentID: m.InstrumentID,
			SchemeCode:   m.SchemeCode,
			Qty:          h.Qty,
			Price:        h.LTP,
			Txns:         []portfolio.PreviewTxn{},
		}
		if strings.HasPrefix(h.ISIN, "INF") && m.InstrumentID == nil {
			r.AssetType = "mf"
		}
		if h.ISIN != "" {
			isin := h.ISIN
			r.ISIN = &isin
		}
		if h.Symbol != "" {
			sym := h.Symbol
			r.Symbol = &sym
		}
		if h.AvgPrice.IsPositive() {
			ap := h.AvgPrice
			r.AvgCost = &ap
		}
		if h.LTP != nil {
			v := h.Qty.Mul(*h.LTP).Round(2)
			r.Value = &v
		}
		p.Rows = append(p.Rows, r)
	}
	return p
}
