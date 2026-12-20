package telegram

// Visual language for every PreBell Telegram message (docs/telegram.md §8). Telegram HTML has no
// colours, so direction is carried by emoji, used the same way everywhere:
//
//	up / positive / buy        🟢 ▲ +1.24%
//	down / negative / avoid    🔴 ▼ −0.85%
//	neutral / mixed / watch    🟡 ◆ (a word: impact direction, mood, call)
//	no change                  ⚪ ▬ 0.00% (a number)
//
// A directional line is a Row (tone.go): "🟢 <b>RELIANCE</b> ▲ +3.20% · ₹1,284.50" — dot first, bold
// name, arrow next to the change. Headlines, digest lines and brief rows all use it.
//
// A message is: emoji + bold title, an italic subtitle (time / source), blank-line separated sections
// with bold headers, "• " bullets, long reasoning in <blockquote expandable>, short link labels and
// an italic footer. Helpers taking "text" escape it; helpers taking "html" expect escaped markup.

import (
	"html"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/shopspring/decimal"
)

// Direction markers.
const (
	UpDot, DownDot, FlatDot       = "🟢", "🔴", "⚪"
	UpArrow, DownArrow, FlatArrow = "▲", "▼", "▬"
)

var hundred = decimal.NewFromInt(100)

func sign(d decimal.Decimal, places int32) int { return d.Round(places).Sign() }

// Dot: 🟢 / 🔴 / ⚪ by sign.
func Dot(d decimal.Decimal) string {
	switch sign(d, 2) {
	case 1:
		return UpDot
	case -1:
		return DownDot
	}
	return FlatDot
}

// Move is a signed percent with its direction: "🟢 ▲ +1.24%", "🔴 ▼ −0.85%", "⚪ ▬ 0.00%".
func Move(pct decimal.Decimal) string {
	p := pct.Round(2)
	if p.IsZero() {
		return FlatDot + " " + FlatArrow + " 0.00%"
	}
	return Dot(p) + " " + Arrow(p) + " " + Pct(p)
}

// MoveINR is a signed rupee amount with its direction: "🟢 ▲ +₹2,345".
func MoveINR(amt decimal.Decimal, places int32) string {
	a := amt.Round(places)
	if a.IsZero() {
		return FlatDot + " " + FlatArrow + " " + INR(a, places)
	}
	return Dot(a) + " " + Arrow(a) + " " + SignedINR(a, places)
}

// MoveINRPct: "🟢 ▲ <b>+₹2,345</b> (+0.19%)" — direction from the amount, the amount in bold.
func MoveINRPct(amt decimal.Decimal, pct *decimal.Decimal, places int32) string {
	a := amt.Round(places)
	var s string
	if a.IsZero() {
		s = FlatDot + " " + FlatArrow + " <b>" + INR(a, places) + "</b>"
	} else {
		s = Dot(a) + " " + Arrow(a) + " <b>" + SignedINR(a, places) + "</b>"
	}
	if pct != nil {
		s += " (" + Pct(pct.Round(2)) + ")"
	}
	return s
}

// PctChange: (now − prev) / prev × 100, or nil when prev is not positive.
func PctChange(now, prev decimal.Decimal) *decimal.Decimal {
	if !prev.IsPositive() {
		return nil
	}
	d := now.Sub(prev).Div(prev).Mul(hundred).Round(2)
	return &d
}

// Num is a plain number with Indian grouping (no ₹): index levels, NAVs.
func Num(d decimal.Decimal, places int32) string { return strings.TrimPrefix(INR(d, places), "₹") }

// ---------- structure ----------

// Title: "☀️ <b>Morning brief</b>" (text is escaped).
func Title(icon, text string) string {
	s := "<b>" + Escape(text) + "</b>"
	if icon != "" {
		s = icon + " " + s
	}
	return s
}

// Subtitle: one italic line under the title (time / source).
func Subtitle(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return "<i>" + Escape(text) + "</i>"
}

// Header: a bold section header with an optional emoji.
func Header(icon, text string) string { return Title(icon, text) }

// Section: header + lines (html), "" when there are no lines.
func Section(header string, lines ...string) string {
	var out []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return ""
	}
	if header == "" {
		return strings.Join(out, "\n")
	}
	return header + "\n" + strings.Join(out, "\n")
}

// Bullet: "• " + html.
func Bullet(htmlText string) string { return "• " + htmlText }

// Expandable wraps long reasoning so the message stays short (tap to expand).
func Expandable(htmlText string) string {
	if strings.TrimSpace(htmlText) == "" {
		return ""
	}
	return "<blockquote expandable>" + strings.TrimSpace(htmlText) + "</blockquote>"
}

// Link: <a href="url">label</a> for http(s) URLs, "" otherwise.
func Link(url, label string) string {
	u := strings.TrimSpace(url)
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return ""
	}
	return `<a href="` + html.EscapeString(u) + `">` + Escape(label) + `</a>`
}

// Footer: the italic last line (disclaimer).
func Footer(text string) string { return Subtitle(text) }

// Blocks joins non-empty blocks with a blank line.
func Blocks(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// Lines joins non-empty lines with a newline.
func Lines(parts ...string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}

// ---------- words ----------

// Cap upper-cases the first letter: "medium (1–3%)" → "Medium (1–3%)".
func Cap(s string) string {
	s = strings.TrimSpace(s)
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// Clip shortens to n runes with an ellipsis.
func Clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); n > 0 && len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// Day: "Fri, 4 Dec".
func Day(t time.Time) string { return t.Format("Mon, 2 Jan") }

// Clock: "6:35 pm".
func Clock(t time.Time) string { return strings.ToLower(t.Format("3:04 PM")) }

// When: "3 Dec, 6:35 pm".
func When(t time.Time) string { return t.Format("2 Jan") + ", " + Clock(t) }

var badges = map[string]string{"buy": "🟢 BUY", "watch": "🟡 WATCH", "avoid": "🔴 AVOID"}

// Badge: "🟢 BUY" · "🟡 WATCH" · "🔴 AVOID".
func Badge(call string) string {
	if b, ok := badges[strings.ToLower(strings.TrimSpace(call))]; ok {
		return b
	}
	return strings.ToUpper(call)
}

// BadgeHTML: Badge with the word in bold — "🟢 <b>BUY</b>".
func BadgeHTML(call string) string {
	return ToneOfWord(call).Dot() + " <b>" + Escape(strings.ToUpper(strings.TrimSpace(call))) + "</b>"
}

// Mood: "🟢 Positive" · "🔴 Negative" · "🟡 Flat" / "🟡 Mixed".
func Mood(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "positive", "bullish", "up":
		return "🟢 Positive"
	case "negative", "bearish", "down":
		return "🔴 Negative"
	case "mixed":
		return "🟡 Mixed"
	case "", "flat", "neutral":
		return "🟡 Flat"
	}
	return "🟡 " + Cap(m)
}

var sourceLabels = map[string]string{
	"et_markets": "ET Markets", "moneycontrol": "Moneycontrol", "bs": "Business Standard", "mint": "Mint",
	"google_news": "Google News", "web_search": "Web search", "nse": "NSE", "bse": "BSE",
}

// SourceLabel: news source key → display name ("bs" → "Business Standard").
func SourceLabel(s string) string {
	if l, ok := sourceLabels[strings.ToLower(strings.TrimSpace(s))]; ok {
		return l
	}
	return s
}
