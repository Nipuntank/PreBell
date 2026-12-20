package review

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"prebell/api/internal/auth"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
)

type starView struct {
	ID           int64            `json:"id"`
	Type         string           `json:"type"` // stock | etf | ... | mf
	InstrumentID *int64           `json:"instrumentId"`
	SchemeCode   *int32           `json:"schemeCode"`
	Symbol       *string          `json:"symbol"`
	Name         string           `json:"name"`
	Price        *decimal.Decimal `json:"price"`
	PriceDate    *string          `json:"priceDate"`
	PriceSource  string           `json:"priceSource"` // live | eod | nav | none
	ChangePct    *decimal.Decimal `json:"changePct"`
	TargetPrice  *decimal.Decimal `json:"targetPrice"`
	ToTargetPct  *decimal.Decimal `json:"toTargetPct"` // how far the target is from the price, %
	Note         *string          `json:"note"`
	CreatedAt    string           `json:"createdAt"`
}

func StarOut(s db.Star) map[string]any {
	return map[string]any{"id": s.ID, "instrumentId": s.InstrumentID, "schemeCode": s.SchemeCode,
		"targetPrice": httpx.Dec(s.TargetPrice), "note": s.Note, "createdAt": s.CreatedAt.Time}
}

// toTarget = (target / price − 1) × 100, rounded to 2 dp.
func toTarget(price, target *decimal.Decimal) *decimal.Decimal {
	if price == nil || target == nil || price.IsZero() {
		return nil
	}
	v := target.Div(*price).Sub(decimal.NewFromInt(1)).Mul(decimal.NewFromInt(100)).Round(2)
	return &v
}

func (s *handlers) listStars(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	rows, err := s.Q.ListStars(ctx, uid)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	navs, err := s.Q.RecentNavsForUserStars(ctx, uid)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	prevNav := map[int32][]decimal.Decimal{} // newest first
	for _, n := range navs {
		prevNav[n.SchemeCode] = append(prevNav[n.SchemeCode], n.Nav)
	}
	today := s.Now().Format("2006-01-02")
	out := make([]starView, 0, len(rows))
	for _, x := range rows {
		v := starView{ID: x.ID, InstrumentID: x.InstrumentID, SchemeCode: x.SchemeCode, Symbol: x.NseSymbol,
			TargetPrice: httpx.Dec(x.TargetPrice), Note: x.Note, PriceSource: "none",
			CreatedAt: x.CreatedAt.Time.Format("2006-01-02T15:04:05Z07:00")}
		if x.SchemeCode != nil {
			v.Type = "mf"
			if x.SchemeName != nil {
				v.Name = *x.SchemeName
			}
			if x.LatestNav.Valid {
				nav := x.LatestNav.Decimal
				v.Price, v.PriceDate, v.PriceSource = &nav, httpx.DateStr(x.LatestNavDate), "nav"
				if h := prevNav[*x.SchemeCode]; len(h) >= 2 && h[0].Equal(nav) {
					v.ChangePct = httpx.Pct(nav, h[1])
				}
			}
		} else {
			if x.Kind != nil {
				v.Type = *x.Kind
			}
			if x.InstrumentName != nil {
				v.Name = *x.InstrumentName
			}
			if x.Ltp.Valid && x.QuotedAt.Valid && x.QuotedAt.Time.In(s.Cfg.Location).Format("2006-01-02") == today {
				p := x.Ltp.Decimal
				d := today
				v.Price, v.PriceDate, v.ChangePct, v.PriceSource = &p, &d, httpx.Dec(x.QChangePct), "live"
			} else if x.Close.Valid {
				p := x.Close.Decimal
				v.Price, v.PriceDate, v.ChangePct, v.PriceSource = &p, httpx.DateStr(x.TradeDate), httpx.Dec(x.ChangePct), "eod"
			}
		}
		v.ToTargetPct = toTarget(v.Price, v.TargetPrice)
		out = append(out, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"stars": out})
}

type starReq struct {
	Symbol       *string          `json:"symbol"`
	InstrumentID *int64           `json:"instrumentId"`
	SchemeCode   *int32           `json:"schemeCode"`
	TargetPrice  *decimal.Decimal `json:"targetPrice"`
	Note         *string          `json:"note"`
}

func nullDec(d *decimal.Decimal) decimal.NullDecimal {
	if d == nil {
		return decimal.NullDecimal{}
	}
	return decimal.NullDecimal{Decimal: *d, Valid: true}
}

func cleanNote(n *string) (*string, error) {
	if n == nil {
		return nil, nil
	}
	t := strings.TrimSpace(*n)
	if t == "" {
		return nil, nil
	}
	if len(t) > 1000 {
		return nil, errors.New("note too long (max 1000 chars)")
	}
	return &t, nil
}

func validTarget(d *decimal.Decimal) bool { return d == nil || d.IsPositive() }

// POST /api/stars — create or update (upsert) a star for a stock/ETF (symbol or instrumentId) or a fund (schemeCode).
func (s *handlers) createStar(w http.ResponseWriter, r *http.Request) {
	var req starReq
	if err := httpx.ReadJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	note, err := cleanNote(req.Note)
	if err != nil || !validTarget(req.TargetPrice) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid note or target price")
		return
	}
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	var star db.Star
	switch {
	case req.SchemeCode != nil:
		if _, err := s.Q.GetMfScheme(ctx, *req.SchemeCode); err != nil {
			httpx.WriteError(w, http.StatusNotFound, "scheme not found")
			return
		}
		star, err = s.Q.UpsertStarScheme(ctx, db.UpsertStarSchemeParams{UserID: uid, SchemeCode: req.SchemeCode,
			TargetPrice: nullDec(req.TargetPrice), Note: note})
	case req.Symbol != nil || req.InstrumentID != nil:
		id := req.InstrumentID
		if id == nil {
			in, err := s.Q.GetInstrumentBySymbol(ctx, strings.ToUpper(strings.TrimSpace(*req.Symbol)))
			if err != nil {
				httpx.WriteError(w, http.StatusNotFound, "instrument not found")
				return
			}
			if in.Kind == "index" {
				httpx.WriteError(w, http.StatusBadRequest, "indices cannot be starred")
				return
			}
			id = &in.ID
		}
		star, err = s.Q.UpsertStarInstrument(ctx, db.UpsertStarInstrumentParams{UserID: uid, InstrumentID: id,
			TargetPrice: nullDec(req.TargetPrice), Note: note})
	default:
		httpx.WriteError(w, http.StatusBadRequest, "give symbol, instrumentId or schemeCode")
		return
	}
	if err != nil {
		if strings.Contains(err.Error(), "foreign key") {
			httpx.WriteError(w, http.StatusNotFound, "instrument not found")
			return
		}
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, StarOut(star))
}

// PATCH /api/stars/{id} — replace target price + note.
func (s *handlers) updateStar(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad id")
		return
	}
	var req struct {
		TargetPrice *decimal.Decimal `json:"targetPrice"`
		Note        *string          `json:"note"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	note, err := cleanNote(req.Note)
	if err != nil || !validTarget(req.TargetPrice) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid note or target price")
		return
	}
	star, err := s.Q.UpdateStar(r.Context(), db.UpdateStarParams{ID: id, UserID: auth.FromContext(r.Context()).ID,
		TargetPrice: nullDec(req.TargetPrice), Note: note})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "star not found")
		return
	}
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, StarOut(star))
}

func (s *handlers) deleteStar(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad id")
		return
	}
	n, err := s.Q.DeleteStar(r.Context(), db.DeleteStarParams{ID: id, UserID: auth.FromContext(r.Context()).ID})
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	if n == 0 {
		httpx.WriteError(w, http.StatusNotFound, "star not found")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": id})
}
