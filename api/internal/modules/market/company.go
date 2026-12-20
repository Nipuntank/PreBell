package market

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
)

type annualRow struct {
	FiscalYear  int32    `json:"fiscalYear"`
	Revenue     *float64 `json:"revenue"`
	Ebitda      *float64 `json:"ebitda"`
	Pat         *float64 `json:"pat"`
	Eps         *float64 `json:"eps"`
	TotalDebt   *float64 `json:"totalDebt"`
	Equity      *float64 `json:"equity"`
	Cfo         *float64 `json:"cfo"`
	SharesOut   *float64 `json:"sharesOut"`
	PublishedOn *string  `json:"publishedOn"`
}

type quarterRow struct {
	QuarterEnd string   `json:"quarterEnd"`
	Revenue    *float64 `json:"revenue"`
	Pat        *float64 `json:"pat"`
	Eps        *float64 `json:"eps"`
}

type shareholdingRow struct {
	QuarterEnd  string   `json:"quarterEnd"`
	PromoterPct *float64 `json:"promoterPct"`
	PledgedPct  *float64 `json:"pledgedPct"`
	FiiPct      *float64 `json:"fiiPct"`
	DiiPct      *float64 `json:"diiPct"`
	MfPct       *float64 `json:"mfPct"`
	PublicPct   *float64 `json:"publicPct"`
}

type corporateAction struct {
	Kind           string   `json:"kind"`
	ExDate         string   `json:"exDate"`
	RecordDate     *string  `json:"recordDate"`
	RatioFrom      *float64 `json:"ratioFrom"`
	RatioTo        *float64 `json:"ratioTo"`
	AmountPerShare *float64 `json:"amountPerShare"`
	Description    *string  `json:"description"`
	Upcoming       bool     `json:"upcoming"`
}

type valuationView struct {
	ValDate        string   `json:"valDate"`
	Price          *float64 `json:"price"`
	McapCr         *float64 `json:"mcapCr"`
	Pe             *float64 `json:"pe"`
	Pb             *float64 `json:"pb"`
	EvEbitda       *float64 `json:"evEbitda"`
	Pe5yMedian     *float64 `json:"pe5yMedian"`
	Pb5yMedian     *float64 `json:"pb5yMedian"`
	SectorPeMedian *float64 `json:"sectorPeMedian"`
	SectorPbMedian *float64 `json:"sectorPbMedian"`
	FairLow        *float64 `json:"fairLow"`
	FairMid        *float64 `json:"fairMid"`
	FairHigh       *float64 `json:"fairHigh"`
}

type reportRef struct {
	ID        int64     `json:"id"`
	Title     *string   `json:"title"`
	Signal    *string   `json:"signal"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

type fundamentalsOut struct {
	Annual           []annualRow       `json:"annual"`
	Quarterly        []quarterRow      `json:"quarterly"`
	Shareholding     []shareholdingRow `json:"shareholding"`
	CorporateActions []corporateAction `json:"corporateActions"`
	Valuation        *valuationView    `json:"valuation"`
	DividendsTTM     *float64          `json:"dividendsTtm"`  // ₹ per share, ex-date in the last 365 days
	DividendYield    *float64          `json:"dividendYield"` // % of the latest close
	LatestReport     *reportRef        `json:"latestReport"`
}

func dateStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

func (s *handlers) fundamentals(w http.ResponseWriter, r *http.Request) {
	in, ok := s.loadInstrument(w, r)
	if !ok {
		return
	}
	out, err := load(r.Context(), s.Pool, auth.FromContext(r.Context()).ID, in.ID)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// querier is satisfied by *pgxpool.Pool and pgx.Tx (tests run inside a rolled-back transaction).
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func load(ctx context.Context, q querier, uid uuid.UUID, id int64) (*fundamentalsOut, error) {
	out := &fundamentalsOut{Annual: []annualRow{}, Quarterly: []quarterRow{}, Shareholding: []shareholdingRow{}, CorporateActions: []corporateAction{}}

	rows, err := q.Query(ctx, `select fiscal_year, revenue::float8, ebitda::float8, pat::float8, eps::float8, total_debt::float8,
			equity::float8, cfo::float8, shares_out::float8, published_on
		from fundamental_annual where instrument_id = $1 order by fiscal_year desc limit 10`, id)
	if err != nil {
		return nil, err
	}
	out.Annual, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (annualRow, error) {
		var a annualRow
		var pub *time.Time
		err := r.Scan(&a.FiscalYear, &a.Revenue, &a.Ebitda, &a.Pat, &a.Eps, &a.TotalDebt, &a.Equity, &a.Cfo, &a.SharesOut, &pub)
		a.PublishedOn = dateStr(pub)
		return a, err
	})
	if err != nil {
		return nil, err
	}

	rows, err = q.Query(ctx, `select quarter_end, revenue::float8, pat::float8, eps::float8
		from fundamental_quarterly where instrument_id = $1 order by quarter_end desc limit 12`, id)
	if err != nil {
		return nil, err
	}
	out.Quarterly, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (quarterRow, error) {
		var q quarterRow
		var d time.Time
		err := r.Scan(&d, &q.Revenue, &q.Pat, &q.Eps)
		q.QuarterEnd = d.Format("2006-01-02")
		return q, err
	})
	if err != nil {
		return nil, err
	}

	rows, err = q.Query(ctx, `select quarter_end, promoter_pct::float8, pledged_pct::float8, fii_pct::float8, dii_pct::float8,
			mf_pct::float8, public_pct::float8
		from shareholding where instrument_id = $1 order by quarter_end desc limit 8`, id)
	if err != nil {
		return nil, err
	}
	out.Shareholding, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (shareholdingRow, error) {
		var h shareholdingRow
		var d time.Time
		err := r.Scan(&d, &h.PromoterPct, &h.PledgedPct, &h.FiiPct, &h.DiiPct, &h.MfPct, &h.PublicPct)
		h.QuarterEnd = d.Format("2006-01-02")
		return h, err
	})
	if err != nil {
		return nil, err
	}

	rows, err = q.Query(ctx, `select kind, ex_date, record_date, ratio_from::float8, ratio_to::float8, amount_per_share::float8,
			description, ex_date > current_date
		from corporate_action where instrument_id = $1 order by ex_date desc limit 20`, id)
	if err != nil {
		return nil, err
	}
	out.CorporateActions, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (corporateAction, error) {
		var a corporateAction
		var ex time.Time
		var rec *time.Time
		err := r.Scan(&a.Kind, &ex, &rec, &a.RatioFrom, &a.RatioTo, &a.AmountPerShare, &a.Description, &a.Upcoming)
		a.ExDate, a.RecordDate = ex.Format("2006-01-02"), dateStr(rec)
		return a, err
	})
	if err != nil {
		return nil, err
	}

	var v valuationView
	var vd time.Time
	err = q.QueryRow(ctx, `select val_date, price::float8, mcap_cr::float8, pe::float8, pb::float8, ev_ebitda::float8,
			pe_5y_median::float8, pb_5y_median::float8, sector_pe_median::float8, sector_pb_median::float8,
			fair_low::float8, fair_mid::float8, fair_high::float8
		from valuation_daily where instrument_id = $1 order by val_date desc limit 1`, id).
		Scan(&vd, &v.Price, &v.McapCr, &v.Pe, &v.Pb, &v.EvEbitda, &v.Pe5yMedian, &v.Pb5yMedian, &v.SectorPeMedian,
			&v.SectorPbMedian, &v.FairLow, &v.FairMid, &v.FairHigh)
	switch {
	case err == nil:
		v.ValDate = vd.Format("2006-01-02")
		out.Valuation = &v
	case err != pgx.ErrNoRows:
		return nil, err
	}

	// Trailing dividends ÷ latest close (instrument_stat; valuation price as fallback). Null when either is missing.
	var divs, price *float64
	if err := q.QueryRow(ctx, `select
			(select sum(amount_per_share)::float8 from corporate_action
			  where instrument_id = $1 and kind = 'dividend' and ex_date > current_date - 365 and ex_date <= current_date),
			coalesce((select close::float8 from instrument_stat where instrument_id = $1),
			         (select price::float8 from valuation_daily where instrument_id = $1 order by val_date desc limit 1))`, id).
		Scan(&divs, &price); err != nil {
		return nil, err
	}
	out.DividendsTTM = divs
	if divs != nil && price != nil && *price > 0 {
		y := *divs / *price * 100
		out.DividendYield = &y
	}

	// The caller's own newest report on this instrument (reports are per user).
	var rep reportRef
	err = q.QueryRow(ctx, `select id, title, signal, status, created_at from report
		where instrument_id = $1 and created_by = $2 order by created_at desc limit 1`, id, uid).
		Scan(&rep.ID, &rep.Title, &rep.Signal, &rep.Status, &rep.CreatedAt)
	switch {
	case err == nil:
		out.LatestReport = &rep
	case err != pgx.ErrNoRows:
		return nil, err
	}
	return out, nil
}
