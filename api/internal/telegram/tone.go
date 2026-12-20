package telegram

// Tone: the one colour language of every PreBell message (docs/telegram.md §8). A directional line
// leads with its dot, then the bold name, then the arrow next to the change:
//
//	🟢 <b>RELIANCE</b> ▲ +3.20% · ₹1,284.50        up / positive / buy
//	🔴 <b>PINELABS</b> ▼ Negative · Medium (1–3%)  down / negative / avoid
//	🟡 <b>IT</b> ◆ Mixed                           neutral / mixed / watch / hold (a word, not a number)
//	⚪ <b>NIFTY 50</b> ▬ 0.00%                     a number that did not move

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

type Tone int

const (
	ToneFlat    Tone = iota // a zero change (⚪ ▬)
	ToneUp                  // 🟢 ▲
	ToneDown                // 🔴 ▼
	ToneNeutral             // 🟡 ◆ — neutral / mixed / watch / hold
)

const (
	NeutralDot, NeutralArrow = "🟡", "◆"
)

func (t Tone) Dot() string {
	switch t {
	case ToneUp:
		return UpDot
	case ToneDown:
		return DownDot
	case ToneNeutral:
		return NeutralDot
	}
	return FlatDot
}

func (t Tone) Arrow() string {
	switch t {
	case ToneUp:
		return UpArrow
	case ToneDown:
		return DownArrow
	case ToneNeutral:
		return NeutralArrow
	}
	return FlatArrow
}

// ToneOf: the tone of a signed number (rounded to 2 places, so 0.001 is flat).
func ToneOf(d decimal.Decimal) Tone {
	switch sign(d, 2) {
	case 1:
		return ToneUp
	case -1:
		return ToneDown
	}
	return ToneFlat
}

var upWords = map[string]bool{"positive": true, "bullish": true, "up": true, "buy": true, "accumulate": true,
	"high": true, "gain": true, "strong_buy": true}
var downWords = map[string]bool{"negative": true, "bearish": true, "down": true, "avoid": true, "sell": true,
	"low": true, "loss": true, "strong_sell": true}

// ToneOfWord: an impact direction, mood, call or signal → tone. Anything that is not clearly up or
// down (neutral, mixed, watch, hold, wait, flat, "") is 🟡 neutral.
func ToneOfWord(w string) Tone {
	w = strings.ToLower(strings.TrimSpace(w))
	switch {
	case upWords[w]:
		return ToneUp
	case downWords[w]:
		return ToneDown
	}
	return ToneNeutral
}

// SignedPct: "+1.24%" / "−0.85%" / "0.00%" (no sign on zero).
func SignedPct(d decimal.Decimal) string {
	p := d.Round(2)
	if p.IsZero() {
		return "0.00%"
	}
	return Pct(p)
}

// Row is the one directional line shape used in headlines, digests and brief sections:
// "🟢 <b>NAME</b> ▲ change · detail · detail". name is plain text (escaped here); change and
// details are HTML (already escaped). Empty details are skipped.
func Row(t Tone, name, change string, details ...string) string {
	s := t.Dot() + " <b>" + Escape(name) + "</b> " + t.Arrow()
	if strings.TrimSpace(change) != "" {
		s += " " + change
	}
	for _, d := range details {
		if strings.TrimSpace(d) != "" {
			s += " · " + d
		}
	}
	return s
}

// ChangeRow: Row for a percent move — "🟢 <b>INFY</b> ▲ +3.20% · ₹1,284.50".
func ChangeRow(name string, pct decimal.Decimal, details ...string) string {
	return Row(ToneOf(pct), name, SignedPct(pct), details...)
}

// ImpactRow: "🔴 <b>PINELABS</b> ▼ Negative · Medium (1–3%)" (direction / size are plain words).
func ImpactRow(symbol, direction, size string) string {
	return Row(ToneOfWord(direction), symbol, Escape(Cap(direction)), Escape(Cap(size)))
}

// CallRow: "🟢 <b>INFY</b> ▲ BUY" (premarket stocks, news picks) — same dot as Badge.
func CallRow(symbol, call string, details ...string) string {
	return Row(ToneOfWord(call), symbol, "<b>"+Escape(strings.ToUpper(strings.TrimSpace(call)))+"</b>", details...)
}

// ---------- confidence score (internal/impact ConfidenceScore) ----------

// confidenceRe reads the plain payload line "Confidence: 72/100 — AI: medium · NSE filing +10".
var confidenceRe = regexp.MustCompile(`^Confidence: (\d{1,3})/100(?: — (.*))?$`)

// ParseConfidence: the score and its why from a payload line (ok false for any other line).
func ParseConfidence(line string) (score int, why string, ok bool) {
	m := confidenceRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return 0, "", false
	}
	v, _ := strconv.Atoi(m[1])
	return v, m[2], true
}

// ScoreDots: 0–100 as five dots, "●●●●○" for 72.
func ScoreDots(v int) string {
	n := max(0, min(5, int(math.Round(float64(v)/20))))
	return strings.Repeat("●", n) + strings.Repeat("○", 5-n)
}

// Confidence: "🎯 <b>Confidence 72/100</b> ●●●●○" + an italic why line (top drivers), "" when v is 0.
func Confidence(v int, why string) string {
	if v <= 0 {
		return ""
	}
	s := fmt.Sprintf("🎯 <b>Confidence %d/100</b> %s", v, ScoreDots(v))
	if why = strings.TrimSpace(why); why != "" {
		s += "\n<i>" + Escape(why) + "</i>"
	}
	return s
}

// ConfidenceTag: the compact form for list lines, "🎯 72/100".
func ConfidenceTag(v int) string {
	if v <= 0 {
		return ""
	}
	return fmt.Sprintf("🎯 %d/100", v)
}

// ---------- rupees in free text ----------

// "INR 73,30,76,811", "Rs. 1407", "Rs 5,000 crore", "₹ 12.5 lakh" (an amount with its own unit keeps it).
var rupeeRe = regexp.MustCompile(`(?i)(?:\bINR|\bRs\.?|₹)\s?(\d[\d,]*(?:\.\d+)?)(\s?(?:lakh crores?|crores?|cr\b|lakhs?|lacs?|bn\b|billion|mn\b|million|k\b|thousand))?`)

// Rupees tidies rupee amounts in AI / headline text: "INR 73,30,76,811" → "₹73.31 cr",
// "Rs 1407" → "₹1,407", "Rs 5,000 crore" → "₹5,000 crore". Plain text in, plain text out.
func Rupees(s string) string {
	return rupeeRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := rupeeRe.FindStringSubmatch(m)
		num, unit := sub[1], sub[2]
		if unit != "" {
			return "₹" + num + unit
		}
		f, err := strconv.ParseFloat(strings.ReplaceAll(num, ",", ""), 64)
		if err != nil {
			return m
		}
		switch {
		case f >= 1e7:
			return "₹" + trimZeros(strconv.FormatFloat(math.Round(f/1e5)/100, 'f', 2, 64)) + " cr"
		case f >= 1e5:
			return "₹" + trimZeros(strconv.FormatFloat(math.Round(f/1e3)/100, 'f', 2, 64)) + " lakh"
		}
		places := int32(0)
		if strings.Contains(num, ".") {
			places = 2
		}
		return INR(decimal.NewFromFloat(f), places)
	})
}

func trimZeros(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// ---------- What to do / Good time to buy (internal/impact Advise) ----------

// AdviceDisclaimer ends every card that carries a What to do line.
const AdviceDisclaimer = "Not investment advice — PreBell's rule-based suggestion."

// actionTones: the colour of each What to do action and Good time to buy verdict (§8). Unknown → 🟡.
var actionTones = map[string]Tone{
	"ADD ON DIPS": ToneUp, "BUY MORE": ToneUp, "CONSIDER BUYING": ToneUp, "YES, LOOKS ATTRACTIVE": ToneUp, "YES": ToneUp,
	"REVIEW / REDUCE": ToneDown, "EXIT": ToneDown, "AVOID FOR NOW": ToneDown, "NOT NOW": ToneDown,
	"HOLD": ToneNeutral, "WAIT & WATCH": ToneNeutral, "BOOK PARTIAL PROFIT": ToneNeutral, "WAIT": ToneNeutral,
}

// ActionTone: 🟢 add / buy / yes, 🔴 reduce / avoid / not now, 🟡 hold / wait / book profit.
func ActionTone(a string) Tone {
	if t, ok := actionTones[strings.ToUpper(strings.TrimSpace(a))]; ok {
		return t
	}
	return ToneNeutral
}

// ActionTag: the compact form for list lines, "👉 HOLD" ("" when there is no action).
func ActionTag(a string) string {
	if a = strings.TrimSpace(a); a == "" {
		return ""
	}
	return "👉 " + Escape(a)
}

var (
	whatToDoRe = regexp.MustCompile(`^What to do: (.+?)(?: — (.*))?$`)
	buyRe      = regexp.MustCompile(`^(Good time to buy(?: more)?): (.+?)(?: — (.*))?$`)
)

// ParseWhatToDo reads the plain payload line "What to do: HOLD — reason".
func ParseWhatToDo(line string) (action, why string, ok bool) {
	m := whatToDoRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// ParseBuyTime reads "Good time to buy: Wait — reason" / "Good time to buy more: Not now — reason".
func ParseBuyTime(line string) (question, verdict, why string, ok bool) {
	m := buyRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return "", "", "", false
	}
	return m[1], m[2], m[3], true
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
