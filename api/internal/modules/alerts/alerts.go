package alerts

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"prebell/api/internal/alerts"
	"prebell/api/internal/auth"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	"prebell/api/internal/telegram"
	"prebell/api/internal/telegram/bot"
)

var ruleKinds = []string{alerts.KindPriceMove, alerts.KindStarredMove, alerts.KindTargetPrice, alerts.KindPortfolioMove,
	alerts.KindNavDrop, alerts.KindMetalMove, alerts.KindWeek52}

type alertView struct {
	ID           int64           `json:"id"`
	Kind         string          `json:"kind"`
	Severity     string          `json:"severity"`
	Status       string          `json:"status"`
	StatusReason *string         `json:"statusReason"`
	Title        string          `json:"title"`
	Lines        []string        `json:"lines"`
	Message      string          `json:"message"`
	Symbol       *string         `json:"symbol"`
	SchemeCode   *int32          `json:"schemeCode"`
	URL          string          `json:"url,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
	SentAt       *time.Time      `json:"sentAt"`
	Attempts     int32           `json:"attempts"`
	LastError    *string         `json:"lastError"`
	Payload      json.RawMessage `json:"-"`
}

func (s *handlers) recentAlerts(w http.ResponseWriter, r *http.Request) {
	uid := auth.FromContext(r.Context()).ID
	lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if lim <= 0 || lim > 200 {
		lim = 50
	}
	rows, err := s.Q.RecentEvents(r.Context(), db.RecentEventsParams{UserID: uid, Lim: int32(lim)})
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	out := make([]alertView, 0, len(rows))
	for _, e := range rows {
		var p telegram.Payload
		_ = json.Unmarshal(e.Payload, &p)
		v := alertView{ID: e.ID, Kind: e.Kind, Severity: e.Severity, Status: e.Status, StatusReason: e.StatusReason, Title: p.Title,
			Lines: p.Lines, Message: e.Message, Symbol: e.NseSymbol, SchemeCode: e.SchemeCode, URL: p.URL, CreatedAt: e.CreatedAt.Time,
			Attempts: e.Attempts, LastError: e.LastError}
		if v.Title == "" {
			first, rest, _ := strings.Cut(e.Message, "\n")
			v.Title = first
			if rest != "" {
				v.Lines = strings.Split(rest, "\n")
			}
		}
		if v.Lines == nil {
			v.Lines = []string{}
		}
		if e.SentAt.Valid {
			t := e.SentAt.Time
			v.SentAt = &t
		}
		out = append(out, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"alerts": out})
}

type ruleView struct {
	ID         int64          `json:"id"`
	Kind       string         `json:"kind"`
	Symbol     *string        `json:"symbol"`
	Name       *string        `json:"name"`
	SchemeCode *int32         `json:"schemeCode"`
	Params     map[string]any `json:"params"`
	Severity   string         `json:"severity"`
	Active     bool           `json:"active"`
	IsDefault  bool           `json:"isDefault"`
	CreatedAt  time.Time      `json:"createdAt"`
}

func ruleOut(rr db.ListRulesRow) ruleView {
	v := ruleView{ID: rr.ID, Kind: rr.Kind, Symbol: rr.NseSymbol, Name: rr.InstrumentName, SchemeCode: rr.SchemeCode, Severity: rr.Severity,
		Active: rr.Active, IsDefault: rr.InstrumentID == nil && rr.SchemeCode == nil, CreatedAt: rr.CreatedAt.Time}
	if rr.SchemeName != nil {
		v.Name = rr.SchemeName
	}
	_ = json.Unmarshal(rr.Params, &v.Params)
	if v.Params == nil {
		v.Params = map[string]any{}
	}
	return v
}

func (s *handlers) listRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	if err := alerts.EnsureDefaults(ctx, s.Q, uid); err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	rows, err := s.Q.ListRules(ctx, uid)
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	defaults, custom, mutes := []ruleView{}, []ruleView{}, []ruleView{}
	now := time.Now()
	for _, rr := range rows {
		v := ruleOut(rr)
		switch {
		case v.IsDefault:
			defaults = append(defaults, v)
		case rr.Kind == alerts.KindMute:
			if until, err := time.Parse(time.RFC3339, fmt.Sprint(v.Params["until"])); err == nil && until.After(now) {
				mutes = append(mutes, v)
			}
		default:
			custom = append(custom, v)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"defaults": defaults, "rules": custom, "mutes": mutes})
}

type ruleReq struct {
	Symbol    *string          `json:"symbol"`
	Kind      *string          `json:"kind"`      // target_price | price_move
	Price     *decimal.Decimal `json:"price"`     // target_price
	Direction *string          `json:"direction"` // above | below (default: from the current price)
	Pct       *float64         `json:"pct"`       // price_move override
	Critical  *float64         `json:"critical"`  // price_move override (optional)
	Active    *bool            `json:"active"`
	Severity  *string          `json:"severity"`
	MuteHours *float64         `json:"muteHours"` // kind 'mute'
}

func (s *handlers) currentPrice(r *http.Request, instrumentID int64) *decimal.Decimal {
	rows, err := s.Q.InstrumentsByIDs(r.Context(), []int64{instrumentID})
	if err != nil || len(rows) == 0 {
		return nil
	}
	x := rows[0]
	if x.Ltp.Valid && x.QuotedAt.Valid && x.QuotedAt.Time.In(s.Cfg.Location).Format("2006-01-02") == time.Now().In(s.Cfg.Location).Format("2006-01-02") {
		v := x.Ltp.Decimal
		return &v
	}
	if x.Close.Valid {
		v := x.Close.Decimal
		return &v
	}
	return nil
}

func (s *handlers) createRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	var req ruleReq
	if err := httpx.ReadJSON(r, &req); err != nil || req.Symbol == nil || req.Kind == nil {
		httpx.WriteError(w, http.StatusBadRequest, "symbol and kind are required")
		return
	}
	sym := strings.ToUpper(strings.TrimSpace(*req.Symbol))
	in, err := s.Q.GetInstrumentBySymbol(ctx, sym)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && in.Kind == "index") {
		httpx.WriteError(w, http.StatusBadRequest, "unknown symbol "+sym)
		return
	}
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	if err := alerts.EnsureDefaults(ctx, s.Q, uid); err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	params := map[string]any{}
	severity := "normal"
	switch *req.Kind {
	case alerts.KindTargetPrice:
		if req.Price == nil || !req.Price.IsPositive() {
			httpx.WriteError(w, http.StatusBadRequest, "price must be a positive number")
			return
		}
		dir := ""
		if req.Direction != nil {
			dir = *req.Direction
		}
		if dir == "" {
			if cur := s.currentPrice(r, in.ID); cur != nil && cur.GreaterThan(*req.Price) {
				dir = "below"
			} else {
				dir = "above"
			}
		}
		if dir != "above" && dir != "below" {
			httpx.WriteError(w, http.StatusBadRequest, "direction must be above or below")
			return
		}
		f, _ := req.Price.Float64()
		params["price"], params["direction"] = f, dir
		severity = "critical"
	case alerts.KindPriceMove:
		if req.Pct == nil || !validPct(req.Pct) || !validPct(req.Critical) {
			httpx.WriteError(w, http.StatusBadRequest, "pct must be between 0.1 and 50")
			return
		}
		params["normal"] = *req.Pct
		if req.Critical != nil {
			if *req.Critical <= *req.Pct {
				httpx.WriteError(w, http.StatusBadRequest, "critical must be larger than pct")
				return
			}
			params["critical"] = *req.Critical
		}
	case alerts.KindMute:
		h := 24.0
		if req.MuteHours != nil {
			h = *req.MuteHours
		}
		if h <= 0 || h > 24*30 {
			httpx.WriteError(w, http.StatusBadRequest, "muteHours must be 0–720")
			return
		}
		if err := bot.MuteSymbol(ctx, s.Q, uid, in.ID, time.Now().Add(time.Duration(h*float64(time.Hour)))); err != nil {
			httpx.NotFoundOrFail(w, err)
			return
		}
		s.listRules(w, r)
		return
	default:
		httpx.WriteError(w, http.StatusBadRequest, "kind must be target_price, price_move or mute")
		return
	}
	if req.Severity != nil {
		if *req.Severity != "critical" && *req.Severity != "normal" && *req.Severity != "digest" {
			httpx.WriteError(w, http.StatusBadRequest, "severity must be critical, normal or digest")
			return
		}
		severity = *req.Severity
	}
	pb, _ := json.Marshal(params)
	rule, err := s.Q.CreateRule(ctx, db.CreateRuleParams{UserID: uid, Kind: *req.Kind, InstrumentID: &in.ID, Params: pb, Severity: severity})
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ruleOut(db.ListRulesRow{ID: rule.ID, UserID: rule.UserID, Kind: rule.Kind, InstrumentID: rule.InstrumentID,
		Params: rule.Params, Severity: rule.Severity, Active: rule.Active, CreatedAt: rule.CreatedAt, NseSymbol: in.NseSymbol, InstrumentName: &in.Name}))
}

func (s *handlers) updateRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad id")
		return
	}
	var req ruleReq
	if err := httpx.ReadJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid body")
		return
	}
	cur, err := s.Q.GetRule(ctx, db.GetRuleParams{ID: id, UserID: uid})
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	params := map[string]any{}
	_ = json.Unmarshal(cur.Params, &params)
	active, severity := cur.Active, cur.Severity
	if req.Active != nil {
		active = *req.Active
	}
	if req.Severity != nil {
		if *req.Severity != "critical" && *req.Severity != "normal" && *req.Severity != "digest" {
			httpx.WriteError(w, http.StatusBadRequest, "severity must be critical, normal or digest")
			return
		}
		severity = *req.Severity
	}
	switch cur.Kind {
	case alerts.KindTargetPrice:
		if req.Price != nil {
			if !req.Price.IsPositive() {
				httpx.WriteError(w, http.StatusBadRequest, "price must be a positive number")
				return
			}
			f, _ := req.Price.Float64()
			params["price"] = f
		}
		if req.Direction != nil {
			if *req.Direction != "above" && *req.Direction != "below" {
				httpx.WriteError(w, http.StatusBadRequest, "direction must be above or below")
				return
			}
			params["direction"] = *req.Direction
		}
	case alerts.KindPriceMove:
		if !validPct(req.Pct) || !validPct(req.Critical) {
			httpx.WriteError(w, http.StatusBadRequest, "pct must be between 0.1 and 50")
			return
		}
		if req.Pct != nil {
			params["normal"] = *req.Pct
		}
		if req.Critical != nil {
			params["critical"] = *req.Critical
		}
	}
	pb, _ := json.Marshal(params)
	if _, err := s.Q.UpdateRule(ctx, db.UpdateRuleParams{ID: id, UserID: uid, Params: pb, Active: active, Severity: severity}); err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	s.listRules(w, r)
}

func (s *handlers) deleteRule(w http.ResponseWriter, r *http.Request) {
	uid := auth.FromContext(r.Context()).ID
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad id")
		return
	}
	n, err := s.Q.DeleteRule(r.Context(), db.DeleteRuleParams{ID: id, UserID: uid})
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	if n == 0 {
		httpx.WriteError(w, http.StatusNotFound, "rule not found (default rules can be switched off, not deleted)")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func validPct(p *float64) bool { return p == nil || (*p >= 0.1 && *p <= 50) }
