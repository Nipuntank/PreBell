package mutualfunds

import (
	"context"
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"prebell/api/internal/httpx"
	"prebell/api/internal/modules/news"
)

type fundPosition struct {
	Name          string   `json:"name"`
	Symbol        *string  `json:"symbol"`
	Isin          *string  `json:"isin"`
	WeightPct     float64  `json:"weightPct"`
	AssetType     string   `json:"assetType"`
	Sector        *string  `json:"sector"`
	MarketValueCr *float64 `json:"marketValueCr"`
}

type bucket struct {
	Key       string  `json:"key"`
	WeightPct float64 `json:"weightPct"`
}

type fundHoldingsOut struct {
	AsOfMonth *string        `json:"asOfMonth"`
	Positions []fundPosition `json:"positions"`
	Sectors   []bucket       `json:"sectors"`
	Assets    []bucket       `json:"assets"`
	Source    *string        `json:"source"`
}

func (s *handlers) fundHoldings(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadScheme(w, r)
	if !ok {
		return
	}
	out, err := loadFundHoldings(r.Context(), s.Pool, m.SchemeCode)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func loadFundHoldings(ctx context.Context, q querier, code int32) (*fundHoldingsOut, error) {
	out := &fundHoldingsOut{Positions: []fundPosition{}, Sectors: []bucket{}, Assets: []bucket{}}
	var month *time.Time
	if err := q.QueryRow(ctx, `select max(as_of_month) from mf_holding where scheme_code = $1`, code).Scan(&month); err != nil {
		return nil, err
	}
	if month == nil {
		return out, nil
	}
	out.AsOfMonth = dateStr(month)
	rows, err := q.Query(ctx, `select h.security_name, i.nse_symbol, h.isin, h.weight_pct::float8, h.asset_type,
			coalesce(h.sector, i.sector), h.market_value_cr::float8, h.source
		from mf_holding h left join instrument i on i.id = h.instrument_id
		where h.scheme_code = $1 and h.as_of_month = $2 order by h.weight_pct desc, h.security_name`, code, *month)
	if err != nil {
		return nil, err
	}
	sectors, assets := map[string]float64{}, map[string]float64{}
	out.Positions, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (fundPosition, error) {
		var p fundPosition
		var src *string
		err := r.Scan(&p.Name, &p.Symbol, &p.Isin, &p.WeightPct, &p.AssetType, &p.Sector, &p.MarketValueCr, &src)
		if src != nil {
			out.Source = src
		}
		sec := "Other"
		if p.Sector != nil && *p.Sector != "" {
			sec = *p.Sector
		} else if p.AssetType != "equity" {
			sec = news.Humanize(p.AssetType)
		}
		sectors[sec] += p.WeightPct
		assets[p.AssetType] += p.WeightPct
		return p, err
	})
	if err != nil {
		return nil, err
	}
	out.Sectors, out.Assets = buckets(sectors), buckets(assets)
	return out, nil
}

func buckets(m map[string]float64) []bucket {
	out := make([]bucket, 0, len(m))
	for k, v := range m {
		out = append(out, bucket{Key: k, WeightPct: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].WeightPct != out[j].WeightPct {
			return out[i].WeightPct > out[j].WeightPct
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// querier is satisfied by *pgxpool.Pool and pgx.Tx (tests run inside a rolled-back transaction).
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func dateStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}
