package agent

// Agent tools (PROJECT_SCOPE §18): Go functions over the database, ALWAYS scoped to the calling user.
// Every result carries dates ("as_of", "date") so the model can quote them (§18 rule 2).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/portfoliodb"
)

// ToolDef describes one custom tool for the model.
type ToolDef struct {
	Name        string
	Label       string // short UI label ("Checking quote")
	Description string
	Props       map[string]any
	Required    []string
	Write       bool // changes user data
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }
func integer(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func enum(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": vals}
}

// ToolDefs is the tool catalogue sent to the model (order is stable for prompt caching).
var ToolDefs = []ToolDef{
	{Name: "search_instrument", Label: "Searching instruments", Description: "Find NSE/BSE stocks, ETFs, indices or mutual funds by name or symbol. Use when the user names a company loosely.",
		Props: map[string]any{"query": str("Company / fund name or symbol, e.g. 'tata motors', 'INFY', 'parag parikh flexi'")}, Required: []string{"query"}},
	{Name: "get_quote", Label: "Checking quote", Description: "Latest price, day change and 52-week range for one or more NSE symbols (live quote in market hours, else last close).",
		Props: map[string]any{"symbols": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "NSE symbols, e.g. [\"INFY\",\"TCS\"] (max 20)"}}, Required: []string{"symbols"}},
	{Name: "get_price_history", Label: "Reading price history", Description: "Split/bonus-adjusted daily price summary for a period: start/end close, return, high/low with dates, max drawdown, average volume and monthly closes.",
		Props: map[string]any{"symbol": str("NSE symbol"), "period": enum("Look-back period", "1m", "3m", "6m", "1y", "3y", "5y")}, Required: []string{"symbol"}},
	{Name: "get_technicals", Label: "Reading technicals", Description: "Latest technical indicators: 50/200-day moving averages, RSI(14), 20-day volume ratio, support/resistance and trend.",
		Props: map[string]any{"symbol": str("NSE symbol")}, Required: []string{"symbol"}},
	{Name: "get_fundamentals", Label: "Reading financials", Description: "Last 5 years of annual results and last 4 quarters (₹ crore) with ratios: margins, ROE, ROCE, debt/equity, interest cover, CFO/PAT, growth.",
		Props: map[string]any{"symbol": str("NSE symbol")}, Required: []string{"symbol"}},
	{Name: "get_valuation", Label: "Checking valuation", Description: "P/E, P/B, EV/EBITDA vs own 5-year median and sector median, fair-value band, and sector peers.",
		Props: map[string]any{"symbol": str("NSE symbol")}, Required: []string{"symbol"}},
	{Name: "get_shareholding", Label: "Reading shareholding", Description: "Quarterly promoter %, pledge %, FII/DII/MF % trend (last 8 quarters).",
		Props: map[string]any{"symbol": str("NSE symbol")}, Required: []string{"symbol"}},
	{Name: "get_news", Label: "Reading news", Description: "News and exchange filings from our own database with impact analysis. target = a symbol, 'portfolio' (the user's holdings) or 'starred'. ALWAYS call this before web_search.",
		Props: map[string]any{"target": str("NSE symbol, 'portfolio' or 'starred'"), "days": integer("Look-back in days (default 7, max 60)")}, Required: []string{"target"}},
	{Name: "get_signal", Label: "Reading signal", Description: "Today's rule-based signal (Buy/Accumulate/Hold/Wait/Avoid) with buy zone, factor scores, red flags, reasons and the signal's paper track record.",
		Props: map[string]any{"symbol": str("NSE symbol")}, Required: []string{"symbol"}},
	{Name: "get_portfolio", Label: "Reading your portfolio", Description: "The user's holdings (stocks, ETFs, mutual funds, other assets): value, invested, P&L, day change, XIRR, allocation by asset class/sector/market cap.",
		Props: map[string]any{}},
	{Name: "get_portfolio_move", Label: "Explaining today's move", Description: "Per-holding contribution to the portfolio's change on a date (default: latest trading day). Use for 'why is my portfolio up/down today?'.",
		Props: map[string]any{"date": str("YYYY-MM-DD, optional")}},
	{Name: "get_mf", Label: "Reading fund", Description: "Mutual fund: latest NAV, 1m/1y/3y/5y returns, category, plan, TER, AUM and top holdings.",
		Props: map[string]any{"scheme": str("AMFI scheme code or fund name")}, Required: []string{"scheme"}},
	{Name: "get_metal_rates", Label: "Checking gold & silver", Description: "Latest IBJA gold/silver rates and 30-day change.", Props: map[string]any{}},
	{Name: "get_market_overview", Label: "Checking the market", Description: "Indices (Nifty 50, Sensex, Bank Nifty, Nifty 500, midcap, smallcap, VIX), FII/DII flows, breadth, global cues and next market holiday.", Props: map[string]any{}},
	{Name: "run_screen", Label: "Running a screen", Description: "Screen Nifty 500 stocks by simple filters (sector, signal, min score, max P/E, min ROE, trend). Returns up to 25 matches sorted by score.",
		Props: map[string]any{"sector": str("Sector name (as in our data, e.g. 'Information Technology')"), "signal": enum("Signal", "buy", "accumulate", "hold", "wait", "avoid"),
			"min_score": num("Minimum composite score 0-100"), "max_pe": num("Maximum P/E"), "min_roe": num("Minimum ROE %"), "trend": enum("Trend", "up", "down", "sideways"),
			"limit": integer("Max rows (default 15, max 25)")}},
	{Name: "star", Label: "Starring", Description: "Add a stock to the user's starred review list (optionally with target price and note). Only when the user asks.",
		Props: map[string]any{"symbol": str("NSE symbol"), "target_price": num("Optional target price ₹"), "note": str("Optional note")}, Required: []string{"symbol"}, Write: true},
	{Name: "unstar", Label: "Unstarring", Description: "Remove a stock from the user's starred list. Only when the user asks.",
		Props: map[string]any{"symbol": str("NSE symbol")}, Required: []string{"symbol"}, Write: true},
	{Name: "add_alert", Label: "Creating alert", Description: "Create an alert rule for the user. kind=price_above / price_below (value = price ₹), price_move (value = % day move), signal_change (no value). Only when the user asks.",
		Props:    map[string]any{"symbol": str("NSE symbol"), "kind": enum("Alert kind", "price_above", "price_below", "price_move", "signal_change"), "value": num("Price ₹ or % move")},
		Required: []string{"symbol", "kind"}, Write: true},
}

// ToolLabel returns the UI label for a tool name (server tools included).
func ToolLabel(name string) string {
	switch name {
	case "web_search":
		return "Searching the web"
	case "web_fetch":
		return "Reading a web page"
	}
	for _, d := range ToolDefs {
		if d.Name == name {
			return d.Label
		}
	}
	return name
}

// Tools executes tool calls against the database for one user.
type Tools struct {
	DB  Querier
	Loc *time.Location
}

// ToolError is a user-visible tool failure (returned to the model as an is_error tool_result).
type ToolError struct{ Msg string }

func (e ToolError) Error() string { return e.Msg }

func terr(format string, a ...any) error { return ToolError{Msg: fmt.Sprintf(format, a...)} }

// Exec runs one tool for userID. Input is the model's raw JSON.
func (t *Tools) Exec(ctx context.Context, userID uuid.UUID, name string, input json.RawMessage) (any, error) {
	var in map[string]any
	if len(input) > 0 {
		if err := json.Unmarshal(input, &in); err != nil {
			return nil, terr("invalid input JSON: %v", err)
		}
	}
	if in == nil {
		in = map[string]any{}
	}
	switch name {
	case "search_instrument":
		return t.searchInstrument(ctx, sArg(in, "query"))
	case "get_quote":
		return t.getQuote(ctx, listArg(in, "symbols"))
	case "get_price_history":
		return t.getPriceHistory(ctx, sArg(in, "symbol"), sArg(in, "period"))
	case "get_technicals":
		return t.getTechnicals(ctx, sArg(in, "symbol"))
	case "get_fundamentals":
		return t.getFundamentals(ctx, sArg(in, "symbol"))
	case "get_valuation":
		return t.getValuation(ctx, sArg(in, "symbol"))
	case "get_shareholding":
		return t.getShareholding(ctx, sArg(in, "symbol"))
	case "get_news":
		return t.getNews(ctx, userID, sArg(in, "target"), iArg(in, "days", 7))
	case "get_signal":
		return t.getSignal(ctx, sArg(in, "symbol"))
	case "get_portfolio":
		return t.getPortfolio(ctx, userID)
	case "get_portfolio_move":
		return t.getPortfolioMove(ctx, userID, sArg(in, "date"))
	case "get_mf":
		return t.getMF(ctx, sArg(in, "scheme"))
	case "get_metal_rates":
		return t.getMetalRates(ctx)
	case "get_market_overview":
		return t.getMarketOverview(ctx)
	case "run_screen":
		return t.runScreen(ctx, in)
	case "star":
		return t.star(ctx, userID, sArg(in, "symbol"), fArg(in, "target_price"), sArg(in, "note"))
	case "unstar":
		return t.unstar(ctx, userID, sArg(in, "symbol"))
	case "add_alert":
		return t.addAlert(ctx, userID, sArg(in, "symbol"), sArg(in, "kind"), fArg(in, "value"))
	}
	return nil, terr("unknown tool %q", name)
}

func sArg(in map[string]any, k string) string {
	switch v := in[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%f", v), "0"), ".")
	}
	return ""
}

func fArg(in map[string]any, k string) *float64 {
	switch v := in[k].(type) {
	case float64:
		return &v
	case string:
		var f float64
		if _, err := fmt.Sscan(strings.ReplaceAll(v, ",", ""), &f); err == nil {
			return &f
		}
	}
	return nil
}

func iArg(in map[string]any, k string, def int) int {
	if f := fArg(in, k); f != nil {
		return int(*f)
	}
	return def
}

func listArg(in map[string]any, k string) []string {
	var out []string
	switch v := in[k].(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case string:
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func (t *Tools) resolve(ctx context.Context, symbol string) (*Instrument, error) {
	if symbol == "" {
		return nil, terr("symbol is required")
	}
	in, err := ResolveSymbol(ctx, t.DB, symbol)
	if errors.Is(err, ErrUnknownSymbol) {
		return nil, terr("no instrument found for %q — try search_instrument", symbol)
	}
	return in, err
}

// ---------------------------------------------------------------------------------------------

func (t *Tools) searchInstrument(ctx context.Context, q string) (any, error) {
	if len(q) < 2 {
		return nil, terr("query too short")
	}
	rows, err := t.DB.Query(ctx, `select coalesce(nse_symbol, bse_code, index_code), name, kind, sector, is_nifty500
		from instrument where is_active and (nse_symbol ilike $1 || '%' or name ilike '%' || $1 || '%' or similarity(name, $1) > 0.3)
		order by (upper(nse_symbol) = upper($1)) desc nulls last, similarity(name, $1) desc, is_nifty500 desc limit 8`, q)
	if err != nil {
		return nil, err
	}
	type hit struct {
		Symbol    *string `json:"symbol"`
		Name      string  `json:"name"`
		Kind      string  `json:"kind"`
		Sector    *string `json:"sector,omitempty"`
		Nifty500  bool    `json:"nifty500,omitempty"`
		SchemeCde *int32  `json:"scheme_code,omitempty"`
	}
	out := []hit{}
	for rows.Next() {
		var h hit
		if err := rows.Scan(&h.Symbol, &h.Name, &h.Kind, &h.Sector, &h.Nifty500); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, h)
	}
	rows.Close()
	mrows, err := t.DB.Query(ctx, `select scheme_code, name from mf_scheme where is_active and name ilike '%' || $1 || '%'
		order by (plan = 'direct') desc nulls last, similarity(name, $1) desc limit 5`, q)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var h hit
		var code int32
		if err := mrows.Scan(&code, &h.Name); err != nil {
			return nil, err
		}
		h.Kind, h.SchemeCde = "mutual_fund", &code
		out = append(out, h)
	}
	return map[string]any{"query": q, "results": out}, mrows.Err()
}

type quote struct {
	Symbol    string   `json:"symbol"`
	Name      string   `json:"name"`
	Price     *float64 `json:"price"`
	ChangePct *float64 `json:"change_pct"`
	AsOf      string   `json:"as_of"`
	Source    string   `json:"source"` // live | close
	High52w   *float64 `json:"high_52w"`
	Low52w    *float64 `json:"low_52w"`
	Return1m  *float64 `json:"return_1m_pct,omitempty"`
	Return1y  *float64 `json:"return_1y_pct,omitempty"`
	Note      string   `json:"note,omitempty"`
	RawChange *float64 `json:"raw_change_pct,omitempty"`
	CorpAct   *AdjInfo `json:"corporate_action,omitempty"`
}

// AdjInfo is a price-adjustment event (split/bonus/demerger or a gap the heuristic matched) on a date.
type AdjInfo struct {
	ExDate      string  `json:"ex_date"`
	PriceFactor float64 `json:"price_factor"`
	Method      string  `json:"method"`
	NeedsReview bool    `json:"needs_review"`
}

// AdjOn returns the applied adjustment with ex_date = day (nil when none).
func AdjOn(ctx context.Context, q Querier, instrumentID int64, day time.Time) *AdjInfo {
	var a AdjInfo
	var d time.Time
	if err := q.QueryRow(ctx, `select ex_date, factor::float8, method, needs_review from adj_factor
		where instrument_id = $1 and applied and ex_date = $2`, instrumentID, day).Scan(&d, &a.PriceFactor, &a.Method, &a.NeedsReview); err != nil {
		return nil
	}
	a.ExDate = dstr(d)
	return &a
}

// loadQuote: live quote if it is at least as new as the last close, else the last close.
func (t *Tools) loadQuote(ctx context.Context, id int64) (*quote, error) {
	var qv quote
	var ltp, qchg, close, prevClose, chg, hi, lo, r1m, r1y *float64
	var quotedAt *time.Time
	var tradeDate *time.Time
	err := t.DB.QueryRow(ctx, `select coalesce(i.nse_symbol, i.index_code, i.bse_code, ''), i.name,
		q.ltp::float8, q.change_pct::float8, q.quoted_at, s.close::float8, s.prev_close::float8, s.change_pct::float8, s.trade_date,
		s.high_52w::float8, s.low_52w::float8, s.return_1m::float8, s.return_1y::float8
		from instrument i left join quote_latest q on q.instrument_id = i.id left join instrument_stat s on s.instrument_id = i.id
		where i.id = $1`, id).Scan(&qv.Symbol, &qv.Name, &ltp, &qchg, &quotedAt, &close, &prevClose, &chg, &tradeDate, &hi, &lo, &r1m, &r1y)
	if err != nil {
		return nil, err
	}
	qv.High52w, qv.Low52w, qv.Return1m, qv.Return1y = rp(hi), rp(lo), rp(r1m), rp(r1y)
	if ltp != nil && quotedAt != nil && (tradeDate == nil || !quotedAt.In(t.Loc).Before(*tradeDate)) {
		qv.Price, qv.ChangePct, qv.Source = rp(ltp), rp(qchg), "live"
		qv.AsOf = quotedAt.In(t.Loc).Format("2006-01-02 15:04 IST")
	} else if close != nil {
		qv.Price, qv.ChangePct, qv.Source, qv.AsOf = rp(close), rp(chg), "close", dstr(*tradeDate)
		// A bonus/split on this date makes the raw day change meaningless (TECHM −47.6%): adjust it.
		if a := AdjOn(ctx, t.DB, id, *tradeDate); a != nil && prevClose != nil && *prevClose > 0 {
			adj := r2((*close/(*prevClose*a.PriceFactor) - 1) * 100)
			qv.RawChange, qv.ChangePct, qv.CorpAct = rp(chg), &adj, a
			qv.Note = fmt.Sprintf("price gap on %s is a corporate action (price factor %.4g, %s); change_pct is adjusted, raw_change_pct is the unadjusted move; 52-week range and returns are unadjusted", a.ExDate, a.PriceFactor, a.Method)
		}
	} else {
		qv.Source, qv.Note = "none", "no price data"
	}
	return &qv, nil
}

func (t *Tools) getQuote(ctx context.Context, symbols []string) (any, error) {
	if len(symbols) == 0 {
		return nil, terr("symbols is required")
	}
	if len(symbols) > 20 {
		symbols = symbols[:20]
	}
	out := []any{}
	for _, s := range symbols {
		in, err := ResolveSymbol(ctx, t.DB, s)
		if errors.Is(err, ErrUnknownSymbol) {
			out = append(out, map[string]any{"symbol": s, "error": "unknown symbol"})
			continue
		}
		if err != nil {
			return nil, err
		}
		q, err := t.loadQuote(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return map[string]any{"quotes": out}, nil
}

var periodDays = map[string]int{"1m": 31, "3m": 92, "6m": 183, "1y": 366, "3y": 1096, "5y": 1827}

func (t *Tools) getPriceHistory(ctx context.Context, symbol, period string) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	if _, ok := periodDays[period]; !ok {
		period = "1y"
	}
	rows, err := t.DB.Query(ctx, `select trade_date, close::float8, high::float8, low::float8, volume
		from price_daily_adj where instrument_id = $1 and trade_date > (select max(trade_date) from price_daily where instrument_id = $1) - $2::int
		order by trade_date`, in.ID, periodDays[period])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type bar struct {
		d          time.Time
		c, h, l    float64
		v          *int64
		hasH, hasL bool
	}
	var bars []bar
	for rows.Next() {
		var b bar
		var h, l *float64
		if err := rows.Scan(&b.d, &b.c, &h, &l, &b.v); err != nil {
			return nil, err
		}
		b.h, b.l = b.c, b.c
		if h != nil {
			b.h = *h
		}
		if l != nil {
			b.l = *l
		}
		bars = append(bars, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(bars) == 0 {
		return map[string]any{"symbol": in.Symbol, "period": period, "note": "no price data"}, nil
	}
	first, last := bars[0], bars[len(bars)-1]
	hi, lo := bars[0], bars[0]
	peak, mdd := bars[0].c, 0.0
	var volSum float64
	var volN int
	monthly := []map[string]any{}
	lastMonth := ""
	for i, b := range bars {
		if b.h > hi.h {
			hi = b
		}
		if b.l < lo.l {
			lo = b
		}
		if b.c > peak {
			peak = b.c
		}
		if dd := (b.c/peak - 1) * 100; dd < mdd {
			mdd = dd
		}
		if b.v != nil {
			volSum += float64(*b.v)
			volN++
		}
		m := b.d.Format("2006-01")
		if i == len(bars)-1 || bars[i+1].d.Format("2006-01") != m {
			if m != lastMonth {
				monthly = append(monthly, map[string]any{"date": dstr(b.d), "close": r2(b.c)})
				lastMonth = m
			}
		}
	}
	if len(monthly) > 24 {
		step := (len(monthly) + 23) / 24
		var thin []map[string]any
		for i := len(monthly) - 1; i >= 0; i -= step {
			thin = append([]map[string]any{monthly[i]}, thin...)
		}
		monthly = thin
	}
	res := map[string]any{
		"symbol": in.Symbol, "name": in.Name, "period": period, "adjusted": "closes adjusted for splits/bonus/demergers",
		"start":            map[string]any{"date": dstr(first.d), "close": r2(first.c)},
		"end":              map[string]any{"date": dstr(last.d), "close": r2(last.c)},
		"return_pct":       r2((last.c/first.c - 1) * 100),
		"high":             map[string]any{"date": dstr(hi.d), "price": r2(hi.h)},
		"low":              map[string]any{"date": dstr(lo.d), "price": r2(lo.l)},
		"max_drawdown_pct": r2(mdd),
		"trading_days":     len(bars),
		"monthly_closes":   monthly,
	}
	if volN > 0 {
		res["avg_volume"] = int64(volSum / float64(volN))
	}
	return res, nil
}

func (t *Tools) getTechnicals(ctx context.Context, symbol string) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	var d time.Time
	var dma50, dma200, rsi, vr, sup, res *float64
	var trend *string
	err = t.DB.QueryRow(ctx, `select trade_date, dma50::float8, dma200::float8, rsi14::float8, vol_ratio_20d::float8,
		support::float8, resistance::float8, trend from technical_daily where instrument_id = $1 order by trade_date desc limit 1`, in.ID).
		Scan(&d, &dma50, &dma200, &rsi, &vr, &sup, &res, &trend)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]any{"symbol": in.Symbol, "note": "no technicals computed for this instrument yet"}, nil
	}
	if err != nil {
		return nil, err
	}
	var close *float64
	_ = t.DB.QueryRow(ctx, `select close::float8 from price_daily_adj where instrument_id = $1 and trade_date = $2`, in.ID, d).Scan(&close)
	out := map[string]any{"symbol": in.Symbol, "name": in.Name, "date": dstr(d), "close": rp(close),
		"dma50": rp(dma50), "dma200": rp(dma200), "rsi14": rp(rsi), "volume_ratio_20d": rp(vr),
		"support": rp(sup), "resistance": rp(res), "trend": trend,
		"price_vs_dma50_pct": pct(close, dma50), "price_vs_dma200_pct": pct(close, dma200),
		"note": "computed on split/bonus-adjusted prices"}
	return out, nil
}

func (t *Tools) getFundamentals(ctx context.Context, symbol string) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	rows, err := t.DB.Query(ctx, `select fiscal_year, revenue::float8, ebitda::float8, ebit::float8, pat::float8, eps::float8,
		total_debt::float8, equity::float8, cash::float8, cfo::float8, interest_expense::float8, shares_out::float8, published_on, source
		from fundamental_annual where instrument_id = $1 order by fiscal_year desc limit 5`, in.ID)
	if err != nil {
		return nil, err
	}
	annual := []map[string]any{}
	type yr struct{ rev, pat *float64 }
	var yrs []yr
	for rows.Next() {
		var fy int
		var rev, ebitda, ebit, pat, eps, debt, eq, cash, cfo, intr, sh *float64
		var pub *time.Time
		var src string
		if err := rows.Scan(&fy, &rev, &ebitda, &ebit, &pat, &eps, &debt, &eq, &cash, &cfo, &intr, &sh, &pub, &src); err != nil {
			rows.Close()
			return nil, err
		}
		a := map[string]any{"fiscal_year": fmt.Sprintf("FY%02d-%02d", (fy-1)%100, fy%100), "revenue_cr": rp(rev), "ebitda_cr": rp(ebitda),
			"pat_cr": rp(pat), "eps": rp(eps), "debt_cr": rp(debt), "equity_cr": rp(eq), "cfo_cr": rp(cfo), "published_on": ds(pub), "source": src}
		if rev != nil && *rev != 0 {
			if ebitda != nil {
				a["ebitda_margin_pct"] = r2(*ebitda / *rev * 100)
			}
			if pat != nil {
				a["pat_margin_pct"] = r2(*pat / *rev * 100)
			}
		}
		if pat != nil && eq != nil && *eq > 0 {
			a["roe_pct"] = r2(*pat / *eq * 100)
		}
		if ebit != nil && eq != nil {
			ce := *eq
			if debt != nil {
				ce += *debt
			}
			if cash != nil {
				ce -= *cash
			}
			if ce > 0 {
				a["roce_pct"] = r2(*ebit / ce * 100)
			}
		}
		if debt != nil && eq != nil && *eq > 0 {
			a["debt_to_equity"] = r2(*debt / *eq)
		}
		if ebit != nil && intr != nil && *intr > 0 {
			a["interest_cover"] = r2(*ebit / *intr)
		}
		if cfo != nil && pat != nil && *pat > 0 {
			a["cfo_to_pat"] = r2(*cfo / *pat)
		}
		annual = append(annual, a)
		yrs = append(yrs, yr{rev, pat})
	}
	rows.Close()
	qrows, err := t.DB.Query(ctx, `select quarter_end, revenue::float8, pat::float8, eps::float8, ebitda::float8, published_on
		from fundamental_quarterly where instrument_id = $1 order by quarter_end desc limit 8`, in.ID)
	if err != nil {
		return nil, err
	}
	defer qrows.Close()
	type qr struct {
		d                time.Time
		rev, pat, eps, e *float64
		pub              *time.Time
	}
	var qs []qr
	for qrows.Next() {
		var x qr
		if err := qrows.Scan(&x.d, &x.rev, &x.pat, &x.eps, &x.e, &x.pub); err != nil {
			return nil, err
		}
		qs = append(qs, x)
	}
	quarters := []map[string]any{}
	for i, x := range qs {
		if i >= 4 {
			break
		}
		m := map[string]any{"quarter_end": dstr(x.d), "revenue_cr": rp(x.rev), "pat_cr": rp(x.pat), "eps": rp(x.eps), "ebitda_cr": rp(x.e), "published_on": ds(x.pub)}
		// YoY vs the same quarter a year earlier
		for _, y := range qs {
			if y.d.Year() == x.d.Year()-1 && y.d.Month() == x.d.Month() {
				m["revenue_yoy_pct"], m["pat_yoy_pct"] = pct(x.rev, y.rev), pct(x.pat, y.pat)
			}
		}
		quarters = append(quarters, m)
	}
	out := map[string]any{"symbol": in.Symbol, "name": in.Name, "sector": in.Sector, "units": "₹ crore; EPS in ₹",
		"annual": annual, "quarters": quarters}
	if len(yrs) >= 4 && yrs[0].rev != nil && yrs[3].rev != nil && *yrs[3].rev > 0 {
		out["revenue_cagr_3y_pct"] = r2((pow(*yrs[0].rev / *yrs[3].rev, 1.0/3) - 1) * 100)
	}
	if len(yrs) >= 4 && yrs[0].pat != nil && yrs[3].pat != nil && *yrs[3].pat > 0 && *yrs[0].pat > 0 {
		out["pat_cagr_3y_pct"] = r2((pow(*yrs[0].pat / *yrs[3].pat, 1.0/3) - 1) * 100)
	}
	if len(annual) == 0 && len(quarters) == 0 {
		out["note"] = "no fundamentals in our database for this instrument"
	}
	return out, nil
}

func (t *Tools) getValuation(ctx context.Context, symbol string) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	var d time.Time
	var price, mcap, pe, pb, ev, pe5, pb5, ev5, spe, spb, sev, fl, fm, fh *float64
	var basis []byte
	err = t.DB.QueryRow(ctx, `select val_date, price::float8, mcap_cr::float8, pe::float8, pb::float8, ev_ebitda::float8,
		pe_5y_median::float8, pb_5y_median::float8, ev_ebitda_5y_median::float8, sector_pe_median::float8, sector_pb_median::float8,
		sector_ev_ebitda_median::float8, fair_low::float8, fair_mid::float8, fair_high::float8, basis
		from valuation_daily where instrument_id = $1 order by val_date desc limit 1`, in.ID).
		Scan(&d, &price, &mcap, &pe, &pb, &ev, &pe5, &pb5, &ev5, &spe, &spb, &sev, &fl, &fm, &fh, &basis)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]any{"symbol": in.Symbol, "note": "no valuation computed for this instrument yet (fundamentals missing?)"}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{"symbol": in.Symbol, "name": in.Name, "sector": in.Sector, "date": dstr(d), "price": rp(price), "market_cap_cr": rp(mcap),
		"pe": rp(pe), "pb": rp(pb), "ev_ebitda": rp(ev),
		"own_5y_median":   map[string]any{"pe": rp(pe5), "pb": rp(pb5), "ev_ebitda": rp(ev5)},
		"sector_median":   map[string]any{"pe": rp(spe), "pb": rp(spb), "ev_ebitda": rp(sev)},
		"fair_value_band": map[string]any{"low": rp(fl), "mid": rp(fm), "high": rp(fh)}}
	var b any
	if json.Unmarshal(basis, &b) == nil {
		out["basis"] = b
	}
	// peers: same sector, largest by market cap
	if in.Sector != nil {
		rows, err := t.DB.Query(ctx, `select i.nse_symbol, v.mcap_cr::float8, v.pe::float8, v.pb::float8, v.ev_ebitda::float8
			from valuation_daily v join instrument i on i.id = v.instrument_id
			where i.sector = $1 and i.id <> $2 and v.val_date = $3 order by v.mcap_cr desc nulls last limit 5`, *in.Sector, in.ID, d)
		if err == nil {
			peers := []map[string]any{}
			for rows.Next() {
				var s *string
				var m, p, b2, e *float64
				if rows.Scan(&s, &m, &p, &b2, &e) == nil {
					peers = append(peers, map[string]any{"symbol": s, "market_cap_cr": rp(m), "pe": rp(p), "pb": rp(b2), "ev_ebitda": rp(e)})
				}
			}
			rows.Close()
			out["peers"] = peers
		}
	}
	return out, nil
}

func (t *Tools) getShareholding(ctx context.Context, symbol string) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	rows, err := t.DB.Query(ctx, `select quarter_end, promoter_pct::float8, pledged_pct::float8, fii_pct::float8, dii_pct::float8,
		mf_pct::float8, public_pct::float8 from shareholding where instrument_id = $1 order by quarter_end desc limit 8`, in.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	qs := []map[string]any{}
	for rows.Next() {
		var d time.Time
		var p, pl, f, di, mf, pub *float64
		if err := rows.Scan(&d, &p, &pl, &f, &di, &mf, &pub); err != nil {
			return nil, err
		}
		qs = append(qs, map[string]any{"quarter_end": dstr(d), "promoter_pct": rp(p), "pledged_pct_of_promoter": rp(pl),
			"fii_pct": rp(f), "dii_pct": rp(di), "mf_pct": rp(mf), "public_pct": rp(pub)})
	}
	out := map[string]any{"symbol": in.Symbol, "name": in.Name, "quarters": qs}
	if len(qs) == 0 {
		out["note"] = "no shareholding data in our database for this instrument"
	}
	return out, rows.Err()
}

func (t *Tools) getNews(ctx context.Context, userID uuid.UUID, target string, days int) (any, error) {
	if days <= 0 {
		days = 7
	}
	if days > 60 {
		days = 60
	}
	var ids []int64
	scope := target
	switch strings.ToLower(target) {
	case "portfolio", "holdings":
		scope = "portfolio"
		rows, err := t.DB.Query(ctx, `select distinct instrument_id from holding where user_id = $1 and instrument_id is not null and qty > 0`, userID)
		if err != nil {
			return nil, err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return nil, err
		}
	case "starred", "stars":
		scope = "starred"
		rows, err := t.DB.Query(ctx, `select instrument_id from star where user_id = $1 and instrument_id is not null`, userID)
		if err != nil {
			return nil, err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return nil, err
		}
	default:
		in, err := t.resolve(ctx, target)
		if err != nil {
			return nil, err
		}
		ids, scope = []int64{in.ID}, in.Symbol
	}
	items := []map[string]any{}
	if len(ids) > 0 {
		rows, err := t.DB.Query(ctx, `
		  select * from (
			select 'news' as kind, n.published_at, i.nse_symbol, n.title, n.url, n.source, n.summary, n.importance,
			       ni.direction, ni.size, ni.horizon, ni.confidence, ni.why
			from news_company nc join news_item n on n.id = nc.news_id join instrument i on i.id = nc.instrument_id
			left join news_impact ni on ni.news_id = n.id and ni.instrument_id = nc.instrument_id
			where nc.instrument_id = any($1) and n.published_at > now() - make_interval(days => $2)
			union all
			select 'filing', f.published_at, i.nse_symbol, f.subject, f.url, f.exchange, f.summary, f.importance,
			       ni.direction, ni.size, ni.horizon, ni.confidence, ni.why
			from filing f join instrument i on i.id = f.instrument_id
			left join news_impact ni on ni.filing_id = f.id and ni.instrument_id = f.instrument_id
			where f.instrument_id = any($1) and f.published_at > now() - make_interval(days => $2)
		  ) x order by importance desc nulls last, published_at desc limit 25`, ids, days)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var kind, title, src string
			var at time.Time
			var sym, url, summary, dir, size, hor, conf *string
			var imp *int16
			var why []byte
			if err := rows.Scan(&kind, &at, &sym, &title, &url, &src, &summary, &imp, &dir, &size, &hor, &conf, &why); err != nil {
				return nil, err
			}
			it := map[string]any{"kind": kind, "published": at.In(t.Loc).Format("2006-01-02 15:04 IST"), "symbol": sym, "title": title,
				"url": url, "source": src, "summary": summary, "importance": imp}
			if dir != nil {
				imp := map[string]any{"direction": dir, "size": size, "horizon": hor, "confidence": conf}
				var w any
				if json.Unmarshal(why, &w) == nil {
					imp["why"] = w
				}
				it["impact"] = imp
			}
			items = append(items, it)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out := map[string]any{"target": scope, "days": days, "items": items}
	if len(ids) == 0 {
		out["note"] = "the user has no " + scope + " instruments"
	} else if len(items) == 0 {
		out["note"] = fmt.Sprintf("no news or filings in our database for the last %d days", days)
	}
	return out, nil
}

func (t *Tools) getSignal(ctx context.Context, symbol string) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	sv, err := LatestSignal(ctx, t.DB, in.ID)
	if err != nil {
		return nil, err
	}
	if sv == nil {
		return map[string]any{"symbol": in.Symbol, "note": "no signal computed for this instrument (signals cover Nifty 500 + held + starred stocks)"}, nil
	}
	tr, err := TrackRecord(ctx, t.DB, in.ID)
	if err != nil {
		return nil, err
	}
	all, err := TrackRecord(ctx, t.DB, 0)
	if err != nil {
		return nil, err
	}
	return map[string]any{"symbol": in.Symbol, "name": in.Name, "signal": sv, "reasons_detail": sv.Reasons,
		"track_record_this_stock": tr, "track_record_all_stocks": all,
		"note": "Signal is computed by code rules (§12.2), not by AI. Factor scores are 0-100 sector percentiles."}, nil
}

func (t *Tools) getPortfolio(ctx context.Context, userID uuid.UUID) (any, error) {
	ov, err := portfoliodb.BuildOverview(ctx, db.New(t.DB), userID, t.Loc)
	if err != nil {
		return nil, err
	}
	hs, err := portfoliodb.LoadHoldings(ctx, db.New(t.DB), userID, t.Loc)
	if err != nil {
		return nil, err
	}
	sort.Slice(hs, func(i, j int) bool { return hs[i].Value.GreaterThan(hs[j].Value) })
	rows := []map[string]any{}
	for i, h := range hs {
		if i >= 40 {
			break
		}
		r := map[string]any{"name": h.Name, "symbol": h.Symbol, "type": h.AssetType, "sector": h.Sector, "qty": f(h.Qty),
			"avg_cost": f(h.AvgCost), "price": fp(h.LTP), "price_as_of": tp(h.PriceAsOf), "value": f(h.Value), "invested": f(h.Invested),
			"pnl": f(h.PnL), "pnl_pct": fp(h.PnLPct), "day_change": fp(h.DayChange), "day_change_pct": fp(h.DayChangePct),
			"weight_pct": f(h.Weight), "xirr_pct": xirrPct(h.XIRR), "account": h.AccountLabel}
		rows = append(rows, r)
	}
	out := map[string]any{"as_of": ov.AsOf, "totals": ov.Totals, "by_type": ov.ByType, "xirr_pct": xirrPct(ov.XIRR),
		"xirr_note": ov.XIRRNote, "allocation": ov.Allocation, "benchmark": ov.Benchmark, "counts": ov.Counts,
		"holdings": rows, "holdings_shown": len(rows), "holdings_total": len(hs)}
	if len(hs) == 0 {
		out["note"] = "the user has no holdings recorded"
	}
	return out, nil
}

func f(d decimal.Decimal) float64 { v, _ := d.Round(2).Float64(); return v }
func fp(d *decimal.Decimal) *float64 {
	if d == nil {
		return nil
	}
	v := f(*d)
	return &v
}
func tp(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return ds(t)
}
func xirrPct(x *float64) *float64 {
	if x == nil {
		return nil
	}
	v := r2(*x * 100)
	return &v
}

func (t *Tools) getPortfolioMove(ctx context.Context, userID uuid.UUID, date string) (any, error) {
	var on *time.Time
	if date != "" {
		d, err := time.ParseInLocation("2006-01-02", date, t.Loc)
		if err != nil {
			return nil, terr("date must be YYYY-MM-DD")
		}
		on = &d
	}
	if on == nil {
		hs, err := portfoliodb.LoadHoldings(ctx, db.New(t.DB), userID, t.Loc)
		if err != nil {
			return nil, err
		}
		return t.moveFromHoldings(ctx, hs), nil
	}
	// A past date: closes (stocks) / NAVs (funds) on that day vs the previous one, today's quantities.
	rows, err := t.DB.Query(ctx, `
	  with h as (select instrument_id, scheme_code, sum(qty)::float8 qty from holding where user_id = $1 and qty > 0 group by 1, 2)
	  select coalesce(i.nse_symbol, i.name), i.sector, h.qty, p.close::float8, pp.close::float8, p.trade_date
	  from h join instrument i on i.id = h.instrument_id
	  join lateral (select close, trade_date from price_daily_adj where instrument_id = h.instrument_id and trade_date <= $2 order by trade_date desc limit 1) p on true
	  join lateral (select close from price_daily_adj where instrument_id = h.instrument_id and trade_date < p.trade_date order by trade_date desc limit 1) pp on true
	  union all
	  select s.name, coalesce(s.category, 'Mutual fund'), h.qty, n.nav::float8, pn.nav::float8, n.nav_date
	  from h join mf_scheme s on s.scheme_code = h.scheme_code
	  join lateral (select nav, nav_date from mf_nav where scheme_code = h.scheme_code and nav_date <= $2 order by nav_date desc limit 1) n on true
	  join lateral (select nav from mf_nav where scheme_code = h.scheme_code and nav_date < n.nav_date order by nav_date desc limit 1) pn on true`, userID, *on)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type mv struct {
		name, sector    string
		change, prevVal float64
		pct             float64
		d               time.Time
	}
	var ms []mv
	for rows.Next() {
		var name string
		var sector *string
		var qty, c, pc float64
		var d time.Time
		if err := rows.Scan(&name, &sector, &qty, &c, &pc, &d); err != nil {
			return nil, err
		}
		m := mv{name: name, change: qty * (c - pc), prevVal: qty * pc, d: d}
		if sector != nil {
			m.sector = *sector
		}
		if pc > 0 {
			m.pct = (c/pc - 1) * 100
		}
		ms = append(ms, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var total, prev float64
	for _, m := range ms {
		total += m.change
		prev += m.prevVal
	}
	sort.Slice(ms, func(i, j int) bool { return abs(ms[i].change) > abs(ms[j].change) })
	list := []map[string]any{}
	for i, m := range ms {
		if i >= 15 {
			break
		}
		c := map[string]any{"name": m.name, "sector": m.sector, "price_date": dstr(m.d), "change_pct": r2(m.pct), "change_inr": r2(m.change)}
		if total != 0 {
			c["share_of_move_pct"] = r2(m.change / total * 100)
		}
		list = append(list, c)
	}
	out := map[string]any{"date": date, "basis": "today's quantities × that day's close vs previous close (other assets excluded)",
		"total_change_inr": r2(total), "contributors": list}
	if prev > 0 {
		out["total_change_pct"] = r2(total / prev * 100)
	}
	return out, nil
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func (t *Tools) moveFromHoldings(ctx context.Context, hs []portfoliodb.HoldingView) map[string]any {
	var total, prev float64
	type c struct {
		h   portfoliodb.HoldingView
		dc  float64
		pct *float64
		ca  *AdjInfo
	}
	var cs []c
	sectors := map[string]float64{}
	for _, h := range hs {
		if h.DayChange == nil {
			continue
		}
		dc := f(*h.DayChange)
		pctv := fp(h.DayChangePct)
		var ca *AdjInfo
		if h.InstrumentID != nil && h.PriceAsOf != nil && h.DayChangePct != nil {
			if a := AdjOn(ctx, t.DB, *h.InstrumentID, *h.PriceAsOf); a != nil {
				raw := f(*h.DayChangePct)
				adj := ((1+raw/100)/a.PriceFactor - 1) * 100
				val := f(h.Value)
				dc = val - val/(1+adj/100)
				v := r2(adj)
				pctv, ca = &v, a
			}
		}
		total += dc
		prev += f(h.Value) - dc
		cs = append(cs, c{h, dc, pctv, ca})
		sec := h.AssetClass
		if h.Sector != nil {
			sec = *h.Sector
		}
		sectors[sec] += dc
	}
	sort.Slice(cs, func(i, j int) bool { return abs(cs[i].dc) > abs(cs[j].dc) })
	list := []map[string]any{}
	for i, x := range cs {
		if i >= 15 {
			break
		}
		m := map[string]any{"name": x.h.Name, "symbol": x.h.Symbol, "type": x.h.AssetType, "sector": x.h.Sector,
			"price_as_of": tp(x.h.PriceAsOf), "price_source": x.h.PriceSource, "change_pct": x.pct, "change_inr": r2(x.dc)}
		if x.ca != nil {
			m["corporate_action"] = x.ca
			m["note"] = "raw price fell because of a corporate action (bonus/split) on " + x.ca.ExDate + "; change shown is adjusted. The holding quantity may not be adjusted yet — check the portfolio page."
		}
		if total != 0 {
			m["share_of_move_pct"] = r2(x.dc / total * 100)
		}
		list = append(list, m)
	}
	bySector := []map[string]any{}
	for k, v := range sectors {
		bySector = append(bySector, map[string]any{"group": k, "change_inr": r2(v)})
	}
	sort.Slice(bySector, func(i, j int) bool {
		return abs(bySector[i]["change_inr"].(float64)) > abs(bySector[j]["change_inr"].(float64))
	})
	out := map[string]any{"date": "latest", "basis": "each holding's latest price vs its previous close (live quote in market hours, else last close/NAV)",
		"total_change_inr": r2(total), "contributors": list, "by_sector": bySector}
	if prev > 0 {
		out["total_change_pct"] = r2(total / prev * 100)
	}
	if len(cs) == 0 {
		out["note"] = "no holdings with a day change"
	}
	return out
}

func (t *Tools) getMF(ctx context.Context, scheme string) (any, error) {
	if scheme == "" {
		return nil, terr("scheme is required")
	}
	var code int32
	if _, err := fmt.Sscan(scheme, &code); err != nil || code <= 0 {
		err := t.DB.QueryRow(ctx, `select scheme_code from mf_scheme where is_active and name ilike '%' || $1 || '%'
			order by (plan = 'direct') desc nulls last, (option_type = 'growth') desc nulls last, similarity(name, $1) desc limit 1`, scheme).Scan(&code)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, terr("no fund found for %q", scheme)
		}
		if err != nil {
			return nil, err
		}
	}
	var name string
	var amc, cat, plan, opt *string
	var ter, aum, nav *float64
	var navDate *time.Time
	err := t.DB.QueryRow(ctx, `select name, amc, category, plan, option_type, expense_ratio::float8, aum_cr::float8, latest_nav::float8, latest_nav_date
		from mf_scheme where scheme_code = $1`, code).Scan(&name, &amc, &cat, &plan, &opt, &ter, &aum, &nav, &navDate)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, terr("no fund with scheme code %d", code)
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{"scheme_code": code, "name": name, "amc": amc, "category": cat, "plan": plan, "option": opt,
		"ter_pct": rp(ter), "aum_cr": rp(aum), "nav": nav, "nav_date": ds(navDate)}
	rets := map[string]any{}
	if navDate != nil && nav != nil {
		for label, days := range map[string]int{"1m": 30, "1y": 365, "3y": 1095, "5y": 1826} {
			var old *float64
			var od *time.Time
			_ = t.DB.QueryRow(ctx, `select nav::float8, nav_date from mf_nav where scheme_code = $1 and nav_date <= $2::date - $3::int
				order by nav_date desc limit 1`, code, *navDate, days).Scan(&old, &od)
			if old != nil && *old > 0 {
				r := (*nav / *old - 1) * 100
				if days >= 365 {
					yrs := float64(days) / 365.0
					r = (pow(*nav / *old, 1/yrs) - 1) * 100
				}
				rets[label] = map[string]any{"pct": r2(r), "from": ds(od), "annualised": days >= 365}
			}
		}
	}
	out["returns"] = rets
	rows, err := t.DB.Query(ctx, `select security_name, weight_pct::float8, as_of_month from mf_holding where scheme_code = $1
		and as_of_month = (select max(as_of_month) from mf_holding where scheme_code = $1) order by weight_pct desc limit 10`, code)
	if err == nil {
		top := []map[string]any{}
		for rows.Next() {
			var n string
			var w float64
			var m time.Time
			if rows.Scan(&n, &w, &m) == nil {
				top = append(top, map[string]any{"name": n, "weight_pct": r2(w), "as_of_month": dstr(m)})
			}
		}
		rows.Close()
		out["top_holdings"] = top
		if len(top) == 0 {
			out["top_holdings_note"] = "no portfolio disclosure loaded for this fund"
		}
	}
	return out, nil
}

func (t *Tools) getMetalRates(ctx context.Context) (any, error) {
	rows, err := t.DB.Query(ctx, `select distinct on (metal) metal, rate_date, session, rate_inr::float8, unit,
		(select m2.rate_inr::float8 from metal_rate m2 where m2.metal = m.metal and m2.rate_date <= m.rate_date - 30 order by m2.rate_date desc, m2.session desc limit 1)
		from metal_rate m order by metal, rate_date desc, session desc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var metal, session, unit string
		var d time.Time
		var rate float64
		var old *float64
		if err := rows.Scan(&metal, &d, &session, &rate, &unit, &old); err != nil {
			return nil, err
		}
		m := map[string]any{"metal": metal, "date": dstr(d), "session": session, "rate_inr": r2(rate), "unit": unit, "source": "IBJA"}
		if old != nil && *old > 0 {
			m["change_30d_pct"] = r2((rate / *old - 1) * 100)
		}
		out = append(out, m)
	}
	return map[string]any{"rates": out}, rows.Err()
}

func (t *Tools) getMarketOverview(ctx context.Context) (any, error) {
	out := map[string]any{}
	rows, err := t.DB.Query(ctx, `select distinct on (index_code) index_code, trade_date, close::float8, change_pct::float8
		from index_value where index_code in ('NIFTY50','SENSEX','BANKNIFTY','NIFTY500','NIFTYMIDCAP100','NIFTYSMALLCAP100','INDIAVIX')
		order by index_code, trade_date desc`)
	if err != nil {
		return nil, err
	}
	idx := []map[string]any{}
	for rows.Next() {
		var code string
		var d time.Time
		var c float64
		var ch *float64
		if err := rows.Scan(&code, &d, &c, &ch); err != nil {
			rows.Close()
			return nil, err
		}
		idx = append(idx, map[string]any{"index": code, "date": dstr(d), "close": r2(c), "change_pct": rp(ch)})
	}
	rows.Close()
	out["indices"] = idx
	var fd time.Time
	var fn, dn *float64
	if err := t.DB.QueryRow(ctx, `select trade_date, fii_net::float8, dii_net::float8 from fii_dii_flow order by trade_date desc limit 1`).Scan(&fd, &fn, &dn); err == nil {
		out["fii_dii_cr"] = map[string]any{"date": dstr(fd), "fii_net": rp(fn), "dii_net": rp(dn)}
	}
	var bd *time.Time
	var adv, dec, hi, lo int
	if err := t.DB.QueryRow(ctx, `select max(trade_date), count(*) filter (where change_pct > 0), count(*) filter (where change_pct < 0),
		count(*) filter (where is_new_high_52w), count(*) filter (where is_new_low_52w)
		from instrument_stat s join instrument i on i.id = s.instrument_id
		where i.is_nifty500 and s.trade_date = (select max(trade_date) from instrument_stat)`).Scan(&bd, &adv, &dec, &hi, &lo); err == nil {
		out["breadth_nifty500"] = map[string]any{"date": ds(bd), "advances": adv, "declines": dec, "new_52w_highs": hi, "new_52w_lows": lo}
	}
	grows, err := t.DB.Query(ctx, `select distinct on (symbol) symbol, quote_date, close::float8, change_pct::float8 from global_quote order by symbol, quote_date desc`)
	if err == nil {
		gl := []map[string]any{}
		names := map[string]string{"^DJI": "Dow Jones", "^IXIC": "Nasdaq", "CL=F": "Crude oil (WTI)", "INR=X": "USD/INR", "^TNX": "US 10Y yield", "GIFTNIFTY": "GIFT Nifty"}
		for grows.Next() {
			var s string
			var d time.Time
			var c float64
			var ch *float64
			if grows.Scan(&s, &d, &c, &ch) == nil {
				gl = append(gl, map[string]any{"symbol": s, "name": names[s], "date": dstr(d), "close": r2(c), "change_pct": rp(ch)})
			}
		}
		grows.Close()
		out["global"] = gl
	}
	var hd time.Time
	var hdesc string
	if err := t.DB.QueryRow(ctx, `select holiday_date, description from market_holiday where exchange = 'NSE' and segment = 'equity'
		and not is_special_session and holiday_date >= (now() at time zone 'Asia/Kolkata')::date order by holiday_date limit 1`).Scan(&hd, &hdesc); err == nil {
		out["next_holiday"] = map[string]any{"date": dstr(hd), "name": hdesc}
	}
	return out, nil
}

func (t *Tools) runScreen(ctx context.Context, in map[string]any) (any, error) {
	limit := iArg(in, "limit", 15)
	if limit <= 0 || limit > 25 {
		limit = 25
	}
	var sector, signal, trend *string
	if s := sArg(in, "sector"); s != "" {
		sector = &s
	}
	if s := strings.ToLower(sArg(in, "signal")); s != "" {
		signal = &s
	}
	if s := strings.ToLower(sArg(in, "trend")); s != "" {
		trend = &s
	}
	rows, err := t.DB.Query(ctx, `
	  with sig as (select distinct on (instrument_id) * from signal_daily order by instrument_id, signal_date desc),
	       val as (select distinct on (instrument_id) * from valuation_daily order by instrument_id, val_date desc),
	       tec as (select distinct on (instrument_id) * from technical_daily order by instrument_id, trade_date desc),
	       fa  as (select distinct on (instrument_id) instrument_id, case when equity > 0 then pat / equity * 100 end as roe
	               from fundamental_annual order by instrument_id, fiscal_year desc)
	  select i.nse_symbol, i.name, i.sector, sig.signal, sig.signal_date, sig.score_total::float8, val.pe::float8, fa.roe::float8,
	         tec.trend, st.close::float8, st.change_pct::float8, st.trade_date
	  from instrument i
	  left join sig on sig.instrument_id = i.id left join val on val.instrument_id = i.id
	  left join tec on tec.instrument_id = i.id left join fa on fa.instrument_id = i.id
	  left join instrument_stat st on st.instrument_id = i.id
	  where i.is_nifty500 and i.is_active
	    and ($1::text is null or i.sector ilike $1)
	    and ($2::text is null or sig.signal = $2)
	    and ($3::float8 is null or sig.score_total >= $3)
	    and ($4::float8 is null or (val.pe > 0 and val.pe <= $4))
	    and ($5::float8 is null or fa.roe >= $5)
	    and ($6::text is null or tec.trend = $6)
	  order by sig.score_total desc nulls last limit $7`, sector, signal, fArg(in, "min_score"), fArg(in, "max_pe"), fArg(in, "min_roe"), trend, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res := []map[string]any{}
	for rows.Next() {
		var sym, sec, sg, tr *string
		var name string
		var sd, pd *time.Time
		var score, pe, roe, close, chg *float64
		if err := rows.Scan(&sym, &name, &sec, &sg, &sd, &score, &pe, &roe, &tr, &close, &chg, &pd); err != nil {
			return nil, err
		}
		res = append(res, map[string]any{"symbol": sym, "name": name, "sector": sec, "signal": sg, "signal_date": ds(sd), "score": rp(score),
			"pe": rp(pe), "roe_pct": rp(roe), "trend": tr, "close": rp(close), "change_pct": rp(chg), "price_date": ds(pd)})
	}
	return map[string]any{"filters": in, "universe": "Nifty 500", "matches": res, "count": len(res)}, rows.Err()
}

func (t *Tools) star(ctx context.Context, userID uuid.UUID, symbol string, target *float64, note string) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	if target != nil && *target <= 0 {
		return nil, terr("target price must be positive")
	}
	var notep *string
	if note != "" {
		if len(note) > 1000 {
			note = note[:1000]
		}
		notep = &note
	}
	var id int64
	err = t.DB.QueryRow(ctx, `insert into star (user_id, instrument_id, target_price, note) values ($1, $2, $3, $4)
		on conflict (user_id, instrument_id) where instrument_id is not null
		do update set target_price = coalesce(excluded.target_price, star.target_price), note = coalesce(excluded.note, star.note)
		returning id`, userID, in.ID, target, notep).Scan(&id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "starred": in.Symbol, "name": in.Name, "target_price": target, "note": notep}, nil
}

func (t *Tools) unstar(ctx context.Context, userID uuid.UUID, symbol string) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	tag, err := t.DB.Exec(ctx, `delete from star where user_id = $1 and instrument_id = $2`, userID, in.ID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return map[string]any{"ok": false, "note": in.Symbol + " was not on the starred list"}, nil
	}
	return map[string]any{"ok": true, "unstarred": in.Symbol}, nil
}

// add_alert writes an alert_rule the Phase 3 engine evaluates:
//
//	price_above / price_below → kind 'target_price', params {"price": x, "direction": "above"|"below"}
//	price_move                → kind 'price_move',   params {"pct": x}
//	signal_change             → kind 'signal_change', params {}
func (t *Tools) addAlert(ctx context.Context, userID uuid.UUID, symbol, kind string, value *float64) (any, error) {
	in, err := t.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	var ruleKind string
	params := map[string]any{"source": "agent"}
	severity := "normal"
	switch kind {
	case "price_above", "price_below":
		if value == nil || *value <= 0 {
			return nil, terr("value (price ₹) is required for %s", kind)
		}
		ruleKind, severity = "target_price", "critical"
		params["price"], params["direction"] = r2(*value), strings.TrimPrefix(kind, "price_")
	case "price_move":
		if value == nil || *value <= 0 || *value > 50 {
			return nil, terr("value (%% move, 0-50) is required for price_move")
		}
		ruleKind = "price_move"
		params["pct"] = r2(*value)
	case "signal_change":
		ruleKind = "signal_change"
	default:
		return nil, terr("kind must be price_above, price_below, price_move or signal_change")
	}
	pj, _ := json.Marshal(params)
	var id int64
	err = t.DB.QueryRow(ctx, `insert into alert_rule (user_id, kind, instrument_id, params, severity) values ($1, $2, $3, $4, $5) returning id`,
		userID, ruleKind, in.ID, pj, severity).Scan(&id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "rule_id": id, "symbol": in.Symbol, "kind": ruleKind, "params": params, "severity": severity,
		"note": "Delivered on Telegram by the alert engine (subject to quiet hours / daily cap)."}, nil
}
