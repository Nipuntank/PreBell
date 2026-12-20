package impact

// Advice: the rule-based "What to do" + "Good time to buy?" that ends the verdict block of every news
// card (docs/telegram.md §8, "What to do"). One pure function (Advise) decides both, so they can never
// contradict; no AI call. It is computed per recipient because it depends on the user's position.
//
// Good time to buy? (stock-level, "buy more" for a holder)
//
//	🔴 Not now   signal Avoid · or negative news with confidence score ≥ 60 · or P/E very stretched
//	             (> 1.6× its 5y median, or > 2.5× the sector) while the price is below the 200-DMA ·
//	             forced when What to do is REVIEW / REDUCE or AVOID FOR NOW
//	🟢 Yes       PreBell score ≥ 60 and (signal Buy / Accumulate or price inside the buy zone) and P/E not
//	             stretched (≤ 1.25× 5y median, ≤ 1.5× sector, or unknown) and the news is not negative with
//	             a score ≥ 40
//	🟡 Wait      everything else (the default)
//
// What to do (about this news). "calm" = no direction (neutral / mixed / not analysed), confidence
// score < 40 or unscored, or a small (<1%) move.
//
//	Held     calm                                                         → 🟡 HOLD (no action needed yet)
//	         negative: large & score ≥ 55, medium & score ≥ 70, or
//	                   medium & score ≥ 50 & signal Avoid / Wait           → 🔴 REVIEW / REDUCE
//	         positive: medium+ & score ≥ 70 & signal Buy / Accumulate &
//	                   buy verdict Yes & weight < 10%                      → 🟢 ADD ON DIPS
//	         positive: large & score ≥ 55 & P&L ≥ +30% & verdict not Yes   → 🟡 BOOK PARTIAL PROFIT
//	         otherwise                                                    → 🟡 HOLD
//	Starred  calm                                                         → 🟡 WAIT & WATCH
//	(or a    negative: medium+ or signal Avoid / Wait                     → 🔴 AVOID FOR NOW
//	market   positive: medium+ & score ≥ 65 & signal Buy / Accumulate &
//	pick)              buy verdict Yes                                    → 🟢 CONSIDER BUYING
//	         otherwise                                                    → 🟡 WAIT & WATCH
//
// EXIT and BUY MORE are deliberately never offered: REVIEW / REDUCE and ADD ON DIPS are the strongest calls.

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"prebell/api/internal/telegram"
)

// Actions (What to do).
const (
	ActHold          = "HOLD"
	ActAddOnDips     = "ADD ON DIPS"
	ActBookProfit    = "BOOK PARTIAL PROFIT"
	ActReviewReduce  = "REVIEW / REDUCE"
	ActConsiderBuy   = "CONSIDER BUYING"
	ActWaitWatch     = "WAIT & WATCH"
	ActAvoidForNow   = "AVOID FOR NOW"
	AdviceDisclaimer = telegram.AdviceDisclaimer
)

// Buy verdicts (Good time to buy?).
const (
	BuyYes    = "Yes, looks attractive"
	BuyWait   = "Wait"
	BuyNotNow = "Not now"
)

// Recipient relations.
const (
	RelHeld    = "held"
	RelStarred = "starred"
	RelMarket  = "market" // a market-wide news pick (the user neither holds nor starred it)
)

// Snapshot is what PreBell knows about the stock now (LoadSnapshots). Nil / "" = not known.
type Snapshot struct {
	ScoreTotal                       *float64 // score_daily.total
	Quality, Value, Growth, Momentum *float64 // its components
	Signal                           string   // signal_daily: buy / accumulate / hold / wait / avoid
	BuyLow, BuyHigh                  *float64 // signal buy zone
	Price                            *float64 // live quote (≤ 1 day old), else last close
	High52, Low52                    *float64 // instrument_stat
	DMA200                           *float64 // technical_daily
	Trend                            string   // technical_daily.trend: up / down / sideways
	PE, PE5y, SectorPE               *float64 // valuation_daily
}

// Position is the user's holding in the stock (nil = unknown, e.g. no price).
type Position struct {
	PnLPct    *float64 // unrealised P&L % on cost
	WeightPct *float64 // % of the user's valued holdings
}

// AdviceInputs: the news analysis, its confidence score, the stock and the user's relation to it.
type AdviceInputs struct {
	Symbol       string
	Direction    string // positive / negative / neutral / mixed; "" = not analysed
	Size         string // small / medium / large
	AIConfidence string
	Score        int    // PreBell confidence score 0–100 (0 = not scored)
	Watch        string // the AI's "watch next" text
	Relation     string // Rel*
	Position     Position
	Stock        Snapshot
}

// Advice is the result. Lines() gives the plain payload lines the Telegram card parses.
type Advice struct {
	Action     string `json:"action"`
	Reason     string `json:"reason"`
	Buy        string `json:"buy"`
	BuyReason  string `json:"buyReason"`
	Held       bool   `json:"held"`
	StockCheck string `json:"stockCheck,omitempty"` // "PreBell score 64/100 … · P/E 32 vs 5y median 40" ("" = no data)
}

// ActionLine: "What to do: HOLD — reason".
func (a Advice) ActionLine() string { return joinDash("What to do: "+a.Action, a.Reason) }

// BuyLine: "Good time to buy: Wait — reason" ("Good time to buy more" for a holder).
func (a Advice) BuyLine() string {
	q := "Good time to buy"
	if a.Held {
		q += " more"
	}
	return joinDash(q+": "+a.Buy, a.BuyReason)
}

// Lines: What to do, Stock check (when known), Good time to buy — in card order.
func (a Advice) Lines() []string {
	if a.Action == "" {
		return nil
	}
	out := []string{a.ActionLine()}
	if a.StockCheck != "" {
		out = append(out, "Stock check: "+a.StockCheck)
	}
	return append(out, a.BuyLine())
}

func joinDash(head, reason string) string {
	if strings.TrimSpace(reason) == "" {
		return head
	}
	return head + " — " + reason
}

// ---------- the rules ----------

func isUp(signal string) bool { s := strings.ToLower(signal); return s == "buy" || s == "accumulate" }
func isDownSignal(signal string) bool {
	s := strings.ToLower(signal)
	return s == "avoid" || s == "wait"
}

func sizeRank(s string) int {
	switch s {
	case "medium":
		return 2
	case "large":
		return 3
	case "small":
		return 1
	}
	return 0
}

// valuation states.
const (
	valUnknown = iota
	valCheap
	valFair
	valStretched
	valVeryStretched
)

func valuationState(s Snapshot) int {
	if s.PE == nil || *s.PE <= 0 {
		return valUnknown
	}
	pe := *s.PE
	if s.PE5y != nil && *s.PE5y > 0 {
		r := pe / *s.PE5y
		switch {
		case r > 1.6:
			return valVeryStretched
		case r > 1.25:
			return valStretched
		case r < 0.9:
			return valCheap
		}
		return valFair
	}
	if s.SectorPE != nil && *s.SectorPE > 0 {
		r := pe / *s.SectorPE
		switch {
		case r > 2.5:
			return valVeryStretched
		case r > 1.5:
			return valStretched
		case r < 0.8:
			return valCheap
		}
		return valFair
	}
	return valUnknown
}

func trendDown(s Snapshot) bool {
	if s.Price != nil && s.DMA200 != nil && *s.DMA200 > 0 {
		return *s.Price < *s.DMA200
	}
	return strings.EqualFold(s.Trend, "down")
}

func inBuyZone(s Snapshot) bool {
	return s.Price != nil && s.BuyLow != nil && s.BuyHigh != nil && *s.Price >= *s.BuyLow && *s.Price <= *s.BuyHigh
}

// Advise applies the rule table in the package comment above.
func Advise(in AdviceInputs) Advice {
	st := in.Stock
	held := in.Relation == RelHeld
	dir := strings.ToLower(in.Direction)
	size := sizeRank(in.Size)
	neg, pos := dir == "negative", dir == "positive"
	val := valuationState(st)
	down := trendDown(st)
	sig := strings.ToLower(st.Signal)

	// Good time to buy?
	buy := BuyWait
	switch {
	case sig == "avoid", neg && in.Score >= 60, val == valVeryStretched && down:
		buy = BuyNotNow
	case st.ScoreTotal != nil && *st.ScoreTotal >= 60 && (isUp(sig) || inBuyZone(st)) && val != valStretched &&
		val != valVeryStretched && !(neg && in.Score >= 40):
		buy = BuyYes
	}

	// What to do.
	calm := (!pos && !neg) || in.Score < 40 || size <= 1
	var act string
	switch {
	case held && calm:
		act = ActHold
	case held && neg:
		if (size == 3 && in.Score >= 55) || (size == 2 && in.Score >= 70) || (size == 2 && in.Score >= 50 && isDownSignal(sig)) {
			act = ActReviewReduce
		} else {
			act = ActHold
		}
	case held && pos:
		w, p := in.Position.WeightPct, in.Position.PnLPct
		switch {
		case size >= 2 && in.Score >= 70 && isUp(sig) && buy == BuyYes && w != nil && *w < 10:
			act = ActAddOnDips
		case size == 3 && in.Score >= 55 && p != nil && *p >= 30 && buy != BuyYes:
			act = ActBookProfit
		default:
			act = ActHold
		}
	case calm:
		act = ActWaitWatch
	case neg:
		if size >= 2 || isDownSignal(sig) {
			act = ActAvoidForNow
		} else {
			act = ActWaitWatch
		}
	default: // positive, not held
		if size >= 2 && in.Score >= 65 && isUp(sig) && buy == BuyYes {
			act = ActConsiderBuy
		} else {
			act = ActWaitWatch
		}
	}
	if act == ActReviewReduce || act == ActAvoidForNow {
		buy = BuyNotNow // a sell / avoid call never sits next to "good time to buy"
	}

	return Advice{
		Action: act, Reason: actionReason(in, act, calm, buy),
		Buy: buy, BuyReason: buyReason(in, buy, val, down),
		Held: held, StockCheck: StockCheck(st),
	}
}

// ---------- reasons (facts only) ----------

func newsPhrase(dir, size string) string {
	sz := SizeLabel(size)
	switch dir {
	case "negative":
		if size == "small" {
			return "the hit is small (<1%)"
		}
		return "a " + sz + " hit"
	case "positive":
		if size == "small" {
			return "the boost is small (<1%)"
		}
		return "a " + sz + " boost"
	case "neutral":
		return "the news is neutral"
	case "mixed":
		return "the news is mixed"
	}
	return "no AI read on this yet"
}

func confPhrase(score int) string {
	switch {
	case score <= 0:
		return "not scored yet"
	case score < 40:
		return fmt.Sprintf("confidence is low (%d/100)", score)
	}
	return fmt.Sprintf("confidence %d/100", score)
}

func signalPhrase(sig string) string {
	if sig == "" {
		return ""
	}
	return "signal " + capWord(strings.ToLower(sig))
}

func pct0(v float64) string { return fmt.Sprintf("%.0f%%", math.Abs(v)) }

func positionPhrase(sym string, p Position) string {
	var parts []string
	if p.PnLPct != nil {
		switch {
		case *p.PnLPct >= 0.5:
			parts = append(parts, "you're up "+pct0(*p.PnLPct))
		case *p.PnLPct <= -0.5:
			parts = append(parts, "you're down "+pct0(*p.PnLPct))
		default:
			parts = append(parts, "you're about flat")
		}
	}
	if p.WeightPct != nil {
		w := *p.WeightPct
		ws := fmt.Sprintf("%.0f%%", w)
		if w < 1 {
			ws = "under 1%"
		}
		parts = append(parts, orStr(sym, "it")+" is "+ws+" of your portfolio")
	}
	return strings.Join(parts, " and ")
}

// listAnd: "a", "a and b", "a, b and c".
func listAnd(xs []string) string {
	var out []string
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			out = append(out, x)
		}
	}
	switch len(out) {
	case 0:
		return ""
	case 1:
		return out[0]
	}
	return strings.Join(out[:len(out)-1], ", ") + " and " + out[len(out)-1]
}

func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	// keep acronyms ("NSE", "Q2") as they are
	if r2, _ := utf8.DecodeRuneInString(s[n:]); unicode.IsUpper(r2) {
		return s
	}
	return string(unicode.ToLower(r)) + s[n:]
}

func watchPhrase(w string) string {
	w = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(w), "."))
	if w == "" {
		return ""
	}
	return "watch: " + telegram.Clip(lowerFirst(w), 110)
}

func actionReason(in AdviceInputs, act string, calm bool, buy string) string {
	dir := strings.ToLower(in.Direction)
	facts := listAnd([]string{newsPhrase(dir, in.Size), confPhrase(in.Score), signalPhrase(in.Stock.Signal)})
	if dir == "" {
		facts = listAnd([]string{newsPhrase(dir, in.Size), signalPhrase(in.Stock.Signal)})
	}
	if in.Relation == RelHeld {
		if p := positionPhrase(in.Symbol, in.Position); p != "" {
			facts += "; " + p
		}
	}
	var verdict string
	withWatch := false
	switch act {
	case ActHold:
		switch {
		case calm:
			verdict, withWatch = "no action needed yet", true
		case dir == "negative":
			verdict, withWatch = "not serious enough to sell on — hold", true
		default:
			verdict, withWatch = "good news, but not strong enough to add on — hold", true
		}
	case ActWaitWatch:
		switch {
		case calm:
			verdict, withWatch = "no action needed yet", true
		case dir == "negative":
			verdict, withWatch = "keep watching before buying", true
		case in.Relation == RelMarket:
			verdict, withWatch = "an idea to research, not strong enough to buy on this news alone", true
		default:
			verdict, withWatch = "not strong enough to buy on this news alone", true
		}
		if buy == BuyYes {
			verdict += "; the stock itself looks attractive"
		}
	case ActAddOnDips:
		verdict = "you could add on dips"
	case ActBookProfit:
		verdict = "you could book part of the gain into the spike"
	case ActReviewReduce:
		verdict, withWatch = "review the position; consider reducing if it doesn't recover", true
	case ActConsiderBuy:
		verdict = "you could consider buying"
		if in.Stock.BuyLow != nil && in.Stock.BuyHigh != nil && !inBuyZone(in.Stock) {
			verdict += ", ideally near the buy zone"
		}
	case ActAvoidForNow:
		verdict, withWatch = "avoid buying for now", true
	}
	s := facts + " — " + verdict
	if w := watchPhrase(in.Watch); withWatch && w != "" {
		s += "; " + w
	}
	return s
}

func buyReason(in AdviceInputs, buy string, val int, down bool) string {
	st := in.Stock
	sig := strings.ToLower(st.Signal)
	var facts []string
	if st.ScoreTotal != nil {
		facts = append(facts, fmt.Sprintf("PreBell score %.0f/100", *st.ScoreTotal))
	}
	if sig != "" {
		facts = append(facts, signalPhrase(sig))
	}
	if z := zonePhrase(st); z != "" {
		facts = append(facts, z)
	}
	switch val {
	case valCheap:
		facts = append(facts, "P/E below its usual")
	case valStretched:
		facts = append(facts, "P/E stretched")
	case valVeryStretched:
		facts = append(facts, "P/E very stretched")
	}
	if st.DMA200 != nil && st.Price != nil {
		if down {
			facts = append(facts, "below the 200-DMA")
		} else {
			facts = append(facts, "above the 200-DMA")
		}
	}
	dir := strings.ToLower(in.Direction)
	switch buy {
	case BuyNotNow:
		var why []string
		if sig == "avoid" {
			why = append(why, "signal Avoid")
		}
		negNews := fmt.Sprintf("negative news (confidence %d/100)", in.Score)
		if dir == "negative" && in.Score >= 60 {
			why = append(why, negNews)
		}
		if val == valVeryStretched && down {
			why = append(why, "P/E very stretched while below the 200-DMA")
		}
		if len(why) == 0 && dir == "negative" && in.Score >= 40 { // forced by REVIEW / REDUCE or AVOID FOR NOW
			why = append(why, negNews)
		}
		if len(why) == 0 {
			why = facts
		}
		return listAnd(why)
	case BuyYes:
		return listAnd(facts)
	}
	if len(facts) == 0 {
		return "not enough data on the stock yet"
	}
	return "mixed: " + listAnd(facts)
}

func zonePhrase(s Snapshot) string {
	if s.Price == nil || s.BuyLow == nil || s.BuyHigh == nil || *s.BuyHigh <= 0 {
		return ""
	}
	p := *s.Price
	switch {
	case inBuyZone(s):
		return "price inside the buy zone"
	case p > *s.BuyHigh:
		return pct0((p/(*s.BuyHigh)-1)*100) + " above the buy zone"
	}
	return "below the buy zone"
}

// ---------- the stock check line ----------

func rupee(v float64) string {
	places := int32(0)
	if v < 500 {
		places = 2
	}
	return telegram.INR(decimal.NewFromFloat(v), places)
}

// StockCheck: "PreBell score 64/100 (strong momentum 77, weak value 27) · Signal Wait, buy zone ₹2,240–₹2,635 ·
// ₹4,130 (7% below 52w high) · above 200-DMA · P/E 32 vs 5y median 37 → cheaper than usual". Missing parts are skipped.
func StockCheck(s Snapshot) string {
	var parts []string
	if s.ScoreTotal != nil {
		p := fmt.Sprintf("PreBell score %.0f/100", *s.ScoreTotal)
		type comp struct {
			name string
			v    *float64
		}
		var best, worst *comp
		for _, c := range []comp{{"quality", s.Quality}, {"value", s.Value}, {"growth", s.Growth}, {"momentum", s.Momentum}} {
			if c.v == nil {
				continue
			}
			c := c
			if best == nil || *c.v > *best.v {
				best = &c
			}
			if worst == nil || *c.v < *worst.v {
				worst = &c
			}
		}
		var f []string
		if best != nil && *best.v >= 60 {
			f = append(f, fmt.Sprintf("strong %s %.0f", best.name, *best.v))
		}
		if worst != nil && *worst.v <= 40 {
			f = append(f, fmt.Sprintf("weak %s %.0f", worst.name, *worst.v))
		}
		if len(f) > 0 {
			p += " (" + strings.Join(f, ", ") + ")"
		}
		parts = append(parts, p)
	}
	if s.Signal != "" {
		p := "Signal " + capWord(strings.ToLower(s.Signal))
		if s.BuyLow != nil && s.BuyHigh != nil && *s.BuyLow > 0 {
			p += ", buy zone " + rupee(*s.BuyLow) + "–" + rupee(*s.BuyHigh)
		}
		parts = append(parts, p)
	}
	if s.Price != nil {
		p := rupee(*s.Price)
		switch {
		case s.High52 != nil && *s.High52 > 0 && *s.Price >= *s.High52*0.97:
			p += " (near 52w high)"
		case s.Low52 != nil && *s.Low52 > 0 && *s.Price <= *s.Low52*1.05:
			p += " (near 52w low)"
		case s.High52 != nil && *s.High52 > 0:
			p += " (" + pct0((1 - *s.Price / *s.High52)*100) + " below 52w high)"
		}
		parts = append(parts, p)
		if s.DMA200 != nil && *s.DMA200 > 0 {
			if *s.Price < *s.DMA200 {
				parts = append(parts, "below 200-DMA")
			} else {
				parts = append(parts, "above 200-DMA")
			}
		}
	}
	if s.PE != nil && *s.PE > 0 {
		p := fmt.Sprintf("P/E %.0f", *s.PE)
		switch {
		case s.PE5y != nil && *s.PE5y > 0:
			p += fmt.Sprintf(" vs 5y median %.0f", *s.PE5y)
			switch r := *s.PE / *s.PE5y; {
			case r < 0.9:
				p += " → cheaper than usual"
			case r > 1.1:
				p += " → dearer than usual"
			}
		case s.SectorPE != nil && *s.SectorPE > 0:
			p += fmt.Sprintf(" vs sector %.0f", *s.SectorPE)
			switch r := *s.PE / *s.SectorPE; {
			case r < 0.8:
				p += " → below sector"
			case r > 1.5:
				p += " → well above sector"
			}
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " · ")
}
