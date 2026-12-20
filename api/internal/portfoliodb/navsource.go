package portfoliodb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/portfolio"
)

// NavHistorySource fetches a scheme's full NAV history (used when the SIP generator needs dates the
// amfi_nav job has not backfilled yet — a scheme only becomes "tracked" once someone holds it).
type NavHistorySource interface {
	History(ctx context.Context, schemeCode int32) ([]portfolio.NavPoint, error)
}

// MFAPI reads https://api.mfapi.in/mf/{code} (free, same source the amfi_nav backfill uses).
type MFAPI struct {
	BaseURL string
	HTTP    *http.Client
}

func (m MFAPI) History(ctx context.Context, code int32) ([]portfolio.NavPoint, error) {
	base := m.BaseURL
	if base == "" {
		base = "https://api.mfapi.in"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/mf/"+strconv.Itoa(int(code)), nil)
	if err != nil {
		return nil, err
	}
	hc := m.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 25 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mfapi: HTTP %d", resp.StatusCode)
	}
	return ParseMFAPI(io.LimitReader(resp.Body, 20<<20))
}

// ParseMFAPI decodes {"data":[{"date":"28-11-2026","nav":"123.45"}, ...]}.
func ParseMFAPI(r io.Reader) ([]portfolio.NavPoint, error) {
	var body struct {
		Data []struct {
			Date string `json:"date"`
			NAV  string `json:"nav"`
		} `json:"data"`
	}
	if err := json.NewDecoder(r).Decode(&body); err != nil {
		return nil, fmt.Errorf("mfapi: bad JSON")
	}
	out := make([]portfolio.NavPoint, 0, len(body.Data))
	for _, d := range body.Data {
		t, err := time.Parse("02-01-2006", d.Date)
		if err != nil {
			continue
		}
		n, err := decimal.NewFromString(d.NAV)
		if err != nil || !n.IsPositive() {
			continue
		}
		out = append(out, portfolio.NavPoint{Date: t, NAV: n})
	}
	return out, nil
}

// SchemeNavs returns NAVs between from and to, backfilling from src when the stored history does not
// start early enough or stops before the scheme's latest NAV date. Inserts never overwrite (do nothing on conflict).
func SchemeNavs(ctx context.Context, q *db.Queries, src NavHistorySource, code int32, from, to time.Time, latestNav pgtype.Date) ([]portfolio.NavPoint, bool, error) {
	b, err := q.SchemeNavBounds(ctx, code)
	if err != nil {
		return nil, false, err
	}
	need := b.N == 0 || !b.FirstDate.Valid || FromDate(b.FirstDate).After(from.AddDate(0, 0, 7))
	if !need && latestNav.Valid && b.LastDate.Valid && FromDate(b.LastDate).Before(FromDate(latestNav)) &&
		FromDate(b.LastDate).Before(to) {
		need = true
	}
	backfilled := false
	if need && src != nil {
		hist, err := src.History(ctx, code)
		if err == nil && len(hist) > 0 {
			dates := make([]pgtype.Date, len(hist))
			navs := make([]decimal.Decimal, len(hist))
			for i, h := range hist {
				dates[i], navs[i] = Date(h.Date), h.NAV
			}
			if _, err := q.InsertNavs(ctx, db.InsertNavsParams{SchemeCode: code, Dates: dates, Navs: navs}); err != nil {
				return nil, false, err
			}
			backfilled = true
		}
	}
	rows, err := q.SchemeNavs(ctx, db.SchemeNavsParams{SchemeCode: code, NavDate: Date(from), NavDate_2: Date(to.AddDate(0, 0, 10))})
	if err != nil {
		return nil, backfilled, err
	}
	out := make([]portfolio.NavPoint, len(rows))
	for i, r := range rows {
		out[i] = portfolio.NavPoint{Date: FromDate(r.NavDate), NAV: r.Nav}
	}
	return out, backfilled, nil
}
