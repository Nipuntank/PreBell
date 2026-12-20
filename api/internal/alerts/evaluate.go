package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/portfoliodb"
	"prebell/api/internal/telegram"
)

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

// Evaluator turns market data + per-user rules into alert_event rows (§19 defaults). Every
// evaluator is idempotent: dedupe keys make re-runs on the same day insert nothing.
type Evaluator struct {
	Q   *db.Queries
	Loc *time.Location
	// Only restricts evaluation to these users (tests, "evaluate me now"); empty = every alert user.
	Only []uuid.UUID
}

func (e *Evaluator) allowed(u uuid.UUID) bool {
	if len(e.Only) == 0 {
		return true
	}
	for _, o := range e.Only {
		if o == u {
			return true
		}
	}
	return false
}

type EvalStats struct {
	Users    int            `json:"users"`
	Inserted int            `json:"inserted"`
	ByKind   map[string]int `json:"byKind,omitempty"`
	Note     string         `json:"note,omitempty"`
}

func (s *EvalStats) add(kind string, ok bool) {
	if !ok {
		return
	}
	s.Inserted++
	if s.ByKind == nil {
		s.ByKind = map[string]int{}
	}
	s.ByKind[kind]++
}

func day(t time.Time) string { return t.Format("2006-01-02") }

// loadRules ensures defaults for every alert user and returns their active rules.
func (e *Evaluator) loadRules(ctx context.Context) ([]uuid.UUID, map[uuid.UUID]*UserRules, error) {
	all, err := e.Q.AlertUsers(ctx)
	if err != nil {
		return nil, nil, err
	}
	users := make([]uuid.UUID, 0, len(all))
	for _, u := range all {
		if e.allowed(u) {
			users = append(users, u)
		}
	}
	for _, u := range users {
		if err := EnsureDefaults(ctx, e.Q, u); err != nil {
			return nil, nil, err
		}
	}
	rows, err := e.Q.RulesForUsers(ctx, users)
	if err != nil {
		return nil, nil, err
	}
	return users, GroupRules(rows), nil
}

// donePrefix loads today's dedupe keys of a user for one prefix (cached per run).
type keyCache struct {
	q    *db.Queries
	keys map[string][]string
}

func (k *keyCache) get(ctx context.Context, user uuid.UUID, prefix string) ([]string, error) {
	ck := user.String() + "|" + prefix
	if v, ok := k.keys[ck]; ok {
		return v, nil
	}
	v, err := k.q.DedupeKeysWithPrefix(ctx, db.DedupeKeysWithPrefixParams{UserID: user, Prefix: prefix})
	if err != nil {
		return nil, err
	}
	k.keys[ck] = v
	return v, nil
}

// PricePoint is the price an evaluator judges: live (today's quote) or EOD (bhavcopy stats).
type PricePoint struct {
	Day       time.Time
	Price     decimal.Decimal
	Prev      *decimal.Decimal
	ChangePct decimal.Decimal
	Low, High *decimal.Decimal // intraday range when known
	Live      bool
}

func nd(d decimal.NullDecimal) *decimal.Decimal {
	if !d.Valid {
		return nil
	}
	v := d.Decimal
	return &v
}

// pickPrice: mode "live" uses only a quote from today (IST); "eod" uses instrument_stat when its
// trade date is within maxAge days of today.
func pickPrice(r db.WatchedInstrumentsRow, mode string, today time.Time, loc *time.Location) *PricePoint {
	if mode == "live" {
		if !r.Ltp.Valid || !r.QuotedAt.Valid || day(r.QuotedAt.Time.In(loc)) != day(today) {
			return nil
		}
		p := &PricePoint{Day: today, Price: r.Ltp.Decimal, Prev: nd(r.QPrevClose), Low: nd(r.DayLow), High: nd(r.DayHigh), Live: true}
		switch {
		case r.QChangePct.Valid:
			p.ChangePct = r.QChangePct.Decimal
		case p.Prev != nil && p.Prev.IsPositive():
			p.ChangePct = p.Price.Sub(*p.Prev).Div(*p.Prev).Mul(decimal.NewFromInt(100))
		default:
			return nil
		}
		return p
	}
	if !r.Close.Valid || !r.TradeDate.Valid || !r.ChangePct.Valid {
		return nil
	}
	td := time.Date(r.TradeDate.Time.Year(), r.TradeDate.Time.Month(), r.TradeDate.Time.Day(), 0, 0, 0, 0, loc)
	if today.Sub(td) > 4*24*time.Hour {
		return nil // stale stats: never alert on old moves
	}
	return &PricePoint{Day: td, Price: r.Close.Decimal, Prev: nd(r.PrevClose), ChangePct: r.ChangePct.Decimal}
}

// Prices evaluates holding / starred day moves, target prices and (EOD) 52-week highs/lows.
// mode = "live" (every tick in market hours, quote_latest) or "eod" (after bhavcopy, instrument_stat).
func (e *Evaluator) Prices(ctx context.Context, now time.Time, mode string) (int, *EvalStats, error) {
	now = now.In(e.Loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, e.Loc)
	users, rules, err := e.loadRules(ctx)
	if err != nil {
		return 0, nil, err
	}
	st := &EvalStats{Users: len(users)}
	rows, err := e.Q.WatchedInstruments(ctx)
	if err != nil {
		return 0, nil, err
	}
	kc := &keyCache{q: e.Q, keys: map[string][]string{}}
	for _, r := range rows {
		ur := rules[r.UserID]
		if ur == nil || r.NseSymbol == nil {
			continue
		}
		p := pickPrice(r, mode, today, e.Loc)
		if p == nil {
			continue
		}
		sym := *r.NseSymbol
		iid := r.InstrumentID
		chg, _ := p.ChangePct.Float64()
		d := day(p.Day)

		// day move: holding rule wins over the starred rule
		var rule Rule
		var levels []float64
		kind := ""
		if r.Held {
			if rl, ok := ur.Default[KindPriceMove]; ok {
				rule, kind = rl, KindPriceMove
				levels = Levels(rl.Num("normal", 3), rl.Num("critical", 5))
			}
			if rl, ok := ur.MoveByInst[iid]; ok {
				rule, kind = rl, KindPriceMove
				levels = Levels(rl.Num("normal", rl.Num("pct", 3)), rl.Num("critical", 0))
			}
		} else if r.Starred {
			if rl, ok := ur.Default[KindStarredMove]; ok {
				rule, kind = rl, KindStarredMove
				levels = Levels(rl.Num("pct", 5), 0)
			}
			if rl, ok := ur.MoveByInst[iid]; ok {
				rule, kind = rl, KindStarredMove
				levels = Levels(rl.Num("normal", rl.Num("pct", 5)), rl.Num("critical", 0))
			}
		}
		if kind != "" {
			prefix := fmt.Sprintf("%s:%s:%d:", kind, d, iid)
			keys, err := kc.get(ctx, r.UserID, prefix)
			if err != nil {
				return 0, nil, err
			}
			if lvl, ok := NextLevel(levels, chg, DoneLevels(keys, prefix)); ok {
				sev := "normal"
				if kind == KindPriceMove && len(levels) == 3 && lvl >= levels[1] {
					sev = "critical"
				}
				ev := moveEvent(r, p, sym, kind, sev, prefix+LevelKey(lvl), lvl)
				ev.RuleID = &rule.ID
				okIns, err := Enqueue(ctx, e.Q, ev)
				if err != nil {
					return 0, nil, err
				}
				st.add(kind, okIns)
			}
		}

		// target prices: custom rules (one-shot) + the star's target (default rule active)
		for _, tr := range ur.Targets[iid] {
			target := decimal.NewFromFloat(tr.Num("price", 0))
			if !target.IsPositive() || !targetHit(p, target, tr.Str("direction")) {
				continue
			}
			ev := targetEvent(r, p, sym, target, fmt.Sprintf("%s:%s:%d:r%d", KindTargetPrice, d, iid, tr.ID), tr.Severity)
			ev.RuleID = &tr.ID
			okIns, err := Enqueue(ctx, e.Q, ev)
			if err != nil {
				return 0, nil, err
			}
			if okIns { // one-shot: a custom target fires once, then the rule switches off
				_, _ = e.Q.UpdateRule(ctx, db.UpdateRuleParams{ID: tr.ID, UserID: r.UserID, Params: mustJSON(tr.Params), Active: false, Severity: tr.Severity})
			}
			st.add(KindTargetPrice, okIns)
		}
		if def, ok := ur.Default[KindTargetPrice]; ok && r.Starred && r.StarTarget.IsPositive() && targetHit(p, r.StarTarget, "") {
			ev := targetEvent(r, p, sym, r.StarTarget, fmt.Sprintf("%s:%s:%d:star:%s", KindTargetPrice, d, iid, r.StarTarget.String()), def.Severity)
			ev.RuleID = &def.ID
			okIns, err := Enqueue(ctx, e.Q, ev)
			if err != nil {
				return 0, nil, err
			}
			st.add(KindTargetPrice, okIns)
		}

		// 52-week high / low (EOD only — the flag comes from the bhavcopy stats)
		if mode == "eod" {
			if def, ok := ur.Default[KindWeek52]; ok {
				for _, side := range []string{"high", "low"} {
					hit := (side == "high" && r.IsNewHigh52w != nil && *r.IsNewHigh52w) || (side == "low" && r.IsNewLow52w != nil && *r.IsNewLow52w)
					if !hit {
						continue
					}
					ev := week52Event(r, p, sym, side, fmt.Sprintf("%s:%s:%d:%s", KindWeek52, d, iid, side), def.Severity)
					ev.RuleID = &def.ID
					okIns, err := Enqueue(ctx, e.Q, ev)
					if err != nil {
						return 0, nil, err
					}
					st.add(KindWeek52, okIns)
				}
			}
		}
	}
	return st.Inserted, st, nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	if b == nil {
		return []byte("{}")
	}
	return b
}

// targetHit: direction "above" → price (or day high) ≥ target; "below" → price (or day low) ≤ target;
// "" (star target) → the target lies inside today's range (low..high, or prev close..price).
func targetHit(p *PricePoint, target decimal.Decimal, direction string) bool {
	lo, hi := p.Price, p.Price
	if p.Low != nil && p.Low.LessThan(lo) {
		lo = *p.Low
	}
	if p.High != nil && p.High.GreaterThan(hi) {
		hi = *p.High
	}
	switch direction {
	case "above":
		return hi.GreaterThanOrEqual(target)
	case "below":
		return lo.LessThanOrEqual(target)
	}
	if p.Low == nil && p.Prev != nil { // EOD: did the day cross the target?
		if p.Prev.LessThan(lo) {
			lo = *p.Prev
		}
		if p.Prev.GreaterThan(hi) {
			hi = *p.Prev
		}
	}
	return lo.LessThanOrEqual(target) && hi.GreaterThanOrEqual(target)
}

func priceLine(p *PricePoint) string {
	s := "Price " + telegram.INR(p.Price, 2)
	if p.Prev != nil {
		s += " · prev close " + telegram.INR(*p.Prev, 2)
	}
	if !p.Live {
		s += " (close " + p.Day.Format("2 Jan") + ")"
	}
	return s
}

func holdLine(r db.WatchedInstrumentsRow, p *PricePoint) string {
	if !r.Held || !r.HeldQty.IsPositive() {
		return ""
	}
	val := r.HeldQty.Mul(p.Price)
	s := fmt.Sprintf("You hold %s (%s)", r.HeldQty.Round(4).String(), telegram.INR(val, 0))
	if p.Prev != nil {
		s += " · today " + telegram.SignedINR(r.HeldQty.Mul(p.Price.Sub(*p.Prev)), 0)
	}
	return s
}

// ---- Telegram HTML (docs/telegram.md §8) ----

// priceWhen: "Live" or "Close on Thu, 3 Dec".
func priceWhen(p *PricePoint) string {
	if p.Live {
		return "Live"
	}
	return "Close on " + telegram.Day(p.Day)
}

// priceHTML: "💰 Price: <b>₹1,234.00</b> · 🟢 ▲ +5.20%" (+ " · Prev close ₹…" when asked).
func priceHTML(p *PricePoint, prev bool) string {
	s := "💰 Price: <b>" + telegram.INR(p.Price, 2) + "</b> · " + telegram.Move(p.ChangePct)
	if prev && p.Prev != nil {
		s += " · Prev close " + telegram.INR(*p.Prev, 2)
	}
	return s
}

// holdHTML: "💼 You hold 10 · ₹12,340 · Today 🟢 ▲ +₹610".
func holdHTML(r db.WatchedInstrumentsRow, p *PricePoint) string {
	if !r.Held || !r.HeldQty.IsPositive() {
		return ""
	}
	s := "💼 You hold " + r.HeldQty.Round(4).String() + " · " + telegram.INR(r.HeldQty.Mul(p.Price), 0)
	if p.Prev != nil {
		s += " · Today " + telegram.MoveINR(r.HeldQty.Mul(p.Price.Sub(*p.Prev)), 0)
	}
	return s
}

func moveEvent(r db.WatchedInstrumentsRow, p *PricePoint, sym, kind, sev, key string, lvl float64) Event {
	when := "today"
	if !p.Live {
		when = "on " + p.Day.Format("2 Jan")
	}
	title := fmt.Sprintf("%s %s %s %s", sym, telegram.Arrow(p.ChangePct), telegram.Pct(p.ChangePct.Round(2)), when)
	lines := []string{priceLine(p)}
	if h := holdLine(r, p); h != "" {
		lines = append(lines, h)
	} else if r.Starred {
		lines = append(lines, "On your review list")
	}
	lines = append(lines, fmt.Sprintf("Crossed your ±%s%% alert", LevelKey(lvl)))
	iid := r.InstrumentID
	return Event{UserID: r.UserID, Kind: kind, Severity: sev, DedupeKey: key, InstrumentID: &iid,
		Message: title + "\n" + strings.Join(lines, "\n"),
		Payload: telegram.Payload{Title: title, Lines: lines, Buttons: telegram.StockButtons(sym, r.Starred), URL: "/company/" + sym,
			HTML: MoveHTML(r, p, sym, sev, lvl)}}
}

// MoveHTML renders a price_move / starred_move alert:
//
//	🟢 <b>INFY</b> ▲ +5.20% · ₹1,234.00
//	<i>Price alert · Live · crossed your ±5% alert</i>
//
//	💼 You hold 10 · ₹12,340 · Today 🟢 ▲ +₹610
//	📊 Prev close ₹1,173.00
func MoveHTML(r db.WatchedInstrumentsRow, p *PricePoint, sym, sev string, lvl float64) string {
	kind := "Price alert"
	if sev == "critical" {
		kind = "🚨 Big move"
	}
	rel := holdHTML(r, p)
	if rel == "" && r.Starred {
		rel = "⭐ On your review list"
	}
	prev := ""
	if p.Prev != nil {
		prev = "📊 Prev close " + telegram.INR(*p.Prev, 2)
	}
	return telegram.Blocks(
		telegram.Lines(telegram.ChangeRow(sym, p.ChangePct, telegram.INR(p.Price, 2)),
			telegram.Subtitle(kind+" · "+priceWhen(p)+" · crossed your ±"+LevelKey(lvl)+"% alert")),
		telegram.Lines(rel, prev),
	)
}

func targetEvent(r db.WatchedInstrumentsRow, p *PricePoint, sym string, target decimal.Decimal, key, sev string) Event {
	title := fmt.Sprintf("🎯 %s hit your target %s", sym, telegram.INR(target, 2))
	lines := []string{priceLine(p) + " · " + telegram.Pct(p.ChangePct.Round(2))}
	if h := holdLine(r, p); h != "" {
		lines = append(lines, h)
	}
	iid := r.InstrumentID
	if sev == "" {
		sev = "critical"
	}
	html := telegram.Blocks(
		telegram.Lines("🎯 <b>"+telegram.Escape(sym)+"</b> hit your target <b>"+telegram.INR(target, 2)+"</b>", telegram.Subtitle("Target alert · "+priceWhen(p))),
		telegram.Lines(priceHTML(p, true), holdHTML(r, p)),
	)
	return Event{UserID: r.UserID, Kind: KindTargetPrice, Severity: sev, DedupeKey: key, InstrumentID: &iid,
		Message: title + "\n" + strings.Join(lines, "\n"),
		Payload: telegram.Payload{Title: title, Lines: lines, Buttons: telegram.StockButtons(sym, r.Starred), URL: "/company/" + sym, HTML: html}}
}

func week52Event(r db.WatchedInstrumentsRow, p *PricePoint, sym, side, key, sev string) Event {
	title := fmt.Sprintf("%s at a new 52-week %s", sym, side)
	lines := []string{priceLine(p) + " · " + telegram.Pct(p.ChangePct.Round(2))}
	level := ""
	if side == "high" && r.High52w.Valid {
		lines = append(lines, "52-week high "+telegram.INR(r.High52w.Decimal, 2))
		level = "📊 52-week high: " + telegram.INR(r.High52w.Decimal, 2)
	}
	if side == "low" {
		if r.Low52w.Valid {
			lines = append(lines, "52-week low "+telegram.INR(r.Low52w.Decimal, 2))
			level = "📊 52-week low: " + telegram.INR(r.Low52w.Decimal, 2)
		}
	}
	iid := r.InstrumentID
	if sev == "" {
		sev = "digest"
	}
	html := telegram.Blocks(
		telegram.Lines(telegram.Row(telegram.ToneOfWord(side), sym, "New 52-week "+side, telegram.INR(p.Price, 2)),
			telegram.Subtitle("52-week alert · "+priceWhen(p))),
		telegram.Lines(priceHTML(p, false), level, holdHTML(r, p)),
	)
	return Event{UserID: r.UserID, Kind: KindWeek52, Severity: sev, DedupeKey: key, InstrumentID: &iid,
		Message: title + "\n" + strings.Join(lines, "\n"),
		Payload: telegram.Payload{Title: title, Lines: lines, Buttons: telegram.StockButtons(sym, r.Starred), URL: "/company/" + sym, HTML: html}}
}

// UnitLabel: IBJA unit → display ("10g" → "10 g", "1kg" → "kg").
func UnitLabel(u string) string {
	switch strings.ToLower(strings.TrimSpace(u)) {
	case "10g":
		return "10 g"
	case "1kg", "kg":
		return "kg"
	case "1g", "g":
		return "g"
	}
	return u
}

// Portfolio checks each user's whole-portfolio day move (Phase 2 valuation) against ±pct.
// It only fires when at least one stock is priced today, so a stale day change never alerts.
func (e *Evaluator) Portfolio(ctx context.Context, now time.Time) (int, *EvalStats, error) {
	now = now.In(e.Loc)
	users, rules, err := e.loadRules(ctx)
	if err != nil {
		return 0, nil, err
	}
	st := &EvalStats{Users: len(users)}
	d := day(now)
	for _, u := range users {
		ur := rules[u]
		if ur == nil {
			continue
		}
		rl, ok := ur.Default[KindPortfolioMove]
		if !ok {
			continue
		}
		hs, err := portfoliodb.LoadHoldings(ctx, e.Q, u, e.Loc)
		if err != nil {
			return 0, nil, err
		}
		fresh := false
		for _, h := range hs {
			if h.AssetType != "mf" && h.PriceAsOf != nil && day(h.PriceAsOf.In(e.Loc)) == d {
				fresh = true
				break
			}
		}
		if !fresh {
			continue
		}
		ov, err := portfoliodb.BuildOverview(ctx, e.Q, u, e.Loc)
		if err != nil {
			return 0, nil, err
		}
		if ov.Totals.DayChangePct == nil {
			continue
		}
		pct, _ := ov.Totals.DayChangePct.Float64()
		prefix := fmt.Sprintf("%s:%s:", KindPortfolioMove, d)
		keys, err := e.Q.DedupeKeysWithPrefix(ctx, db.DedupeKeysWithPrefixParams{UserID: u, Prefix: prefix})
		if err != nil {
			return 0, nil, err
		}
		lvl, ok := NextLevel(Levels(rl.Num("pct", 2), 0), pct, DoneLevels(keys, prefix))
		if !ok {
			continue
		}
		t := ov.Totals
		title := fmt.Sprintf("💼 Portfolio %s %s today", telegram.Arrow(*t.DayChangePct), telegram.Pct(*t.DayChangePct))
		lines := []string{fmt.Sprintf("Day %s · value %s", telegram.SignedINR(t.DayChange, 0), telegram.INR(t.Value, 0))}
		for i, m := range ov.Movers {
			if i == 3 {
				break
			}
			if m.Symbol != nil && m.DayChangePct != nil && m.DayChange != nil {
				lines = append(lines, fmt.Sprintf("%s %s (%s)", *m.Symbol, telegram.Pct(*m.DayChangePct), telegram.SignedINR(*m.DayChange, 0)))
			}
		}
		lines = append(lines, fmt.Sprintf("Crossed your ±%s%% alert", LevelKey(lvl)))
		okIns, err := Enqueue(ctx, e.Q, Event{UserID: u, RuleID: &rl.ID, Kind: KindPortfolioMove, Severity: orDefault(rl.Severity, "normal"),
			DedupeKey: prefix + LevelKey(lvl), Message: title + "\n" + strings.Join(lines, "\n"),
			Payload: telegram.Payload{Title: title, Lines: lines, URL: "/portfolio", HTML: PortfolioMoveHTML(ov, lvl)}})
		if err != nil {
			return 0, nil, err
		}
		st.add(KindPortfolioMove, okIns)
	}
	return st.Inserted, st, nil
}

// PortfolioMoveHTML renders a portfolio_move alert:
//
//	🔴 <b>Portfolio</b> ▼ −2.10% · −₹12,345 today
//	<i>Portfolio alert · crossed your ±2% alert</i>
//
//	💰 Value: <b>₹5,87,000</b>
//
//	📊 <b>Top movers</b>
//	🔴 <b>TCS</b> ▼ −3.20% · −₹4,000
func PortfolioMoveHTML(ov *portfoliodb.Overview, lvl float64) string {
	t := ov.Totals
	pct := decimal.Zero
	if t.DayChangePct != nil {
		pct = *t.DayChangePct
	}
	head := telegram.ChangeRow("Portfolio", pct, telegram.SignedINR(t.DayChange, 0)+" today")
	var movers []string
	for i, m := range ov.Movers {
		if i == 3 {
			break
		}
		if m.Symbol != nil && m.DayChangePct != nil && m.DayChange != nil {
			movers = append(movers, telegram.ChangeRow(*m.Symbol, *m.DayChangePct, telegram.SignedINR(*m.DayChange, 0)))
		}
	}
	return telegram.Blocks(
		telegram.Lines(head, telegram.Subtitle("Portfolio alert · crossed your ±"+LevelKey(lvl)+"% alert")),
		"💰 Value: <b>"+telegram.INR(t.Value, 0)+"</b>",
		telegram.Section(telegram.Header("📊", "Top movers"), movers...),
	)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// NavDrops alerts when a held fund's latest NAV fell ≥ pct vs the previous NAV (after the AMFI job).
func (e *Evaluator) NavDrops(ctx context.Context, now time.Time) (int, *EvalStats, error) {
	now = now.In(e.Loc)
	users, rules, err := e.loadRules(ctx)
	if err != nil {
		return 0, nil, err
	}
	st := &EvalStats{Users: len(users)}
	for _, u := range users {
		ur := rules[u]
		if ur == nil {
			continue
		}
		rl, ok := ur.Default[KindNavDrop]
		if !ok {
			continue
		}
		hs, err := portfoliodb.LoadHoldings(ctx, e.Q, u, e.Loc)
		if err != nil {
			return 0, nil, err
		}
		for _, h := range hs {
			if h.AssetType != "mf" || h.SchemeCode == nil || h.DayChangePct == nil || h.MF == nil || h.MF.NAVDate == nil {
				continue
			}
			navDate, err := time.ParseInLocation("2006-01-02", *h.MF.NAVDate, e.Loc)
			if err != nil || now.Sub(navDate) > 4*24*time.Hour {
				continue
			}
			pct, _ := h.DayChangePct.Float64()
			if pct > -rl.Num("pct", 2) {
				continue
			}
			sc := *h.SchemeCode
			title := fmt.Sprintf("📉 %s NAV %s", shortName(h.Name), telegram.Pct(*h.DayChangePct))
			lines := []string{}
			if h.LTP != nil {
				lines = append(lines, fmt.Sprintf("NAV %s on %s", h.LTP.StringFixed(4), navDate.Format("2 Jan")))
			}
			if h.DayChange != nil {
				lines = append(lines, fmt.Sprintf("Your holding %s · day %s", telegram.INR(h.Value, 0), telegram.SignedINR(*h.DayChange, 0)))
			}
			html := telegram.Blocks(
				telegram.Lines(NavHead(shortName(h.Name), h.LTP, *h.DayChangePct), telegram.Subtitle("NAV drop · Mutual fund · NAV of "+telegram.Day(navDate))),
				fundHoldHTML(h.Value, h.DayChange),
			)
			okIns, err := Enqueue(ctx, e.Q, Event{UserID: u, RuleID: &rl.ID, Kind: KindNavDrop, Severity: orDefault(rl.Severity, "normal"),
				DedupeKey: fmt.Sprintf("%s:%s:%d", KindNavDrop, *h.MF.NAVDate, sc), SchemeCode: &sc,
				Message: title + "\n" + strings.Join(lines, "\n"),
				Payload: telegram.Payload{Title: title, Lines: lines, URL: fmt.Sprintf("/fund/%d", sc), HTML: html}})
			if err != nil {
				return 0, nil, err
			}
			st.add(KindNavDrop, okIns)
		}
	}
	return st.Inserted, st, nil
}

// NavHead: "🔴 <b>Parag Parikh Flexi Cap</b> ▼ −2.30% · NAV 78.1234".
func NavHead(name string, nav *decimal.Decimal, pct decimal.Decimal) string {
	n := ""
	if nav != nil {
		n = "NAV " + nav.StringFixed(4)
	}
	return telegram.ChangeRow(name, pct, n)
}

// fundHoldHTML: "💼 Your holding: <b>₹1,23,456</b> · Day 🔴 ▼ −₹2,900".
func fundHoldHTML(value decimal.Decimal, day *decimal.Decimal) string {
	s := "💼 Your holding: <b>" + telegram.INR(value, 0) + "</b>"
	if day != nil {
		s += " · Day " + telegram.MoveINR(*day, 0)
	}
	return s
}

func shortName(s string) string {
	if r := []rune(s); len(r) > 48 {
		return string(r[:47]) + "…"
	}
	return s
}

// MetalChange is the latest IBJA rate vs the previous day's closing rate (PM, else AM).
type MetalChange struct {
	Metal     string
	Date      time.Time
	Session   string
	Rate      decimal.Decimal
	Unit      string
	Prev      decimal.Decimal
	PrevDate  time.Time
	ChangePct decimal.Decimal
}

// MetalChanges computes the change per metal from rows ordered metal, date desc, session desc.
func MetalChanges(rows []db.MetalRecentRow) map[string]MetalChange {
	out := map[string]MetalChange{}
	byMetal := map[string][]db.MetalRecentRow{}
	for _, r := range rows {
		byMetal[r.Metal] = append(byMetal[r.Metal], r)
	}
	for m, rs := range byMetal {
		latest := rs[0]
		for _, r := range rs[1:] {
			if r.RateDate.Time.Equal(latest.RateDate.Time) {
				continue
			}
			if !r.RateInr.IsPositive() {
				break
			}
			out[m] = MetalChange{Metal: m, Date: latest.RateDate.Time, Session: latest.Session, Rate: latest.RateInr, Unit: latest.Unit,
				Prev: r.RateInr, PrevDate: r.RateDate.Time,
				ChangePct: latest.RateInr.Sub(r.RateInr).Div(r.RateInr).Mul(decimal.NewFromInt(100)).Round(2)}
			break
		}
	}
	return out
}

var metalLabel = map[string]string{"gold_999": "Gold 24K", "silver_999": "Silver"}

// MetalHTML renders a metal_move alert:
//
//	🟢 <b>Gold 24K</b> ▲ +1.60% · ₹78,000 per 10 g
//	<i>🪙 IBJA PM rate · Thu, 3 Dec</i>
//
//	📅 Previous: ₹76,770 on Wed, 2 Dec
func MetalHTML(label string, c MetalChange) string {
	return telegram.Blocks(
		telegram.Lines(telegram.ChangeRow(label, c.ChangePct, telegram.INR(c.Rate, 0)+" per "+UnitLabel(c.Unit)),
			telegram.Subtitle("🪙 IBJA "+strings.ToUpper(c.Session)+" rate · "+telegram.Day(c.Date))),
		"📅 Previous: "+telegram.INR(c.Prev, 0)+" on "+telegram.Day(c.PrevDate),
	)
}

// Metals alerts every alert user with an active metal_move rule when gold / silver moved ≥ pct.
func (e *Evaluator) Metals(ctx context.Context, now time.Time) (int, *EvalStats, error) {
	now = now.In(e.Loc)
	rows, err := e.Q.MetalRecent(ctx, pgtype.Date{Time: now.AddDate(0, 0, -10), Valid: true})
	if err != nil {
		return 0, nil, err
	}
	changes := MetalChanges(rows)
	users, rules, err := e.loadRules(ctx)
	if err != nil {
		return 0, nil, err
	}
	st := &EvalStats{Users: len(users)}
	for _, metal := range []string{"gold_999", "silver_999"} {
		c, ok := changes[metal]
		if !ok || now.Sub(c.Date) > 4*24*time.Hour {
			continue
		}
		pct, _ := c.ChangePct.Float64()
		d := c.Date.Format("2006-01-02")
		for _, u := range users {
			ur := rules[u]
			if ur == nil {
				continue
			}
			rl, ok := ur.Default[KindMetalMove]
			if !ok {
				continue
			}
			prefix := fmt.Sprintf("%s:%s:%s:", KindMetalMove, d, metal)
			keys, err := e.Q.DedupeKeysWithPrefix(ctx, db.DedupeKeysWithPrefixParams{UserID: u, Prefix: prefix})
			if err != nil {
				return 0, nil, err
			}
			lvl, ok := NextLevel(Levels(rl.Num("pct", 1.5), 0), pct, DoneLevels(keys, prefix))
			if !ok {
				continue
			}
			title := fmt.Sprintf("🪙 %s %s %s", metalLabel[metal], telegram.Arrow(c.ChangePct), telegram.Pct(c.ChangePct))
			lines := []string{fmt.Sprintf("%s/%s (IBJA %s, %s) vs %s on %s", telegram.INR(c.Rate, 0), c.Unit, strings.ToUpper(c.Session),
				c.Date.Format("2 Jan"), telegram.INR(c.Prev, 0), c.PrevDate.Format("2 Jan"))}
			okIns, err := Enqueue(ctx, e.Q, Event{UserID: u, RuleID: &rl.ID, Kind: KindMetalMove, Severity: orDefault(rl.Severity, "normal"),
				DedupeKey: prefix + LevelKey(lvl), Message: title + "\n" + strings.Join(lines, "\n"),
				Payload: telegram.Payload{Title: title, Lines: lines, URL: "/metals", HTML: MetalHTML(metalLabel[metal], c)}})
			if err != nil {
				return 0, nil, err
			}
			st.add(KindMetalMove, okIns)
		}
	}
	return st.Inserted, st, nil
}
