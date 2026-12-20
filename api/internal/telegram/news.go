package telegram

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NewsCard is the one layout for news-driven alerts — news_impact / filing (internal/impact) and
// news_pick (internal/newspicks). It keeps the original PreBell news layout and adds the colour
// (🟢 ▲ positive / 🔴 ▼ negative / 🟡 ◆ neutral) and the confidence score:
//
//	📰 <b>PINELABS · Regulatory action / penalty</b>
//	<i>You hold PINELABS · Google News · 4 Dec, 3:17 am</i>
//
//	<b>Pine Labs faces ₹73.31 cr tax demand after IT assessment</b>
//
//	🔴 Impact: <b>Negative ▼ · Medium (1–3%)</b> · Next session · Confidence Medium
//	🎯 Confidence score: <b>58/100</b> ●●●○○
//	👉 <b>What to do:</b> 🟡 <b>HOLD</b> — the hit is small (&lt;1%), confidence 43/100 and signal Avoid — no action needed yet
//	📊 <b>Stock check:</b> PreBell score 39/100 · Signal Avoid, buy zone ₹60.43–₹71.09 · ₹173.41 (32% below 52w high) · …
//	⏱️ <b>Good time to buy more?</b> 🔴 <b>Not now</b> — signal Avoid
//	<blockquote expandable><b>Why it matters for PINELABS:</b> Pine Labs received an income tax demand …
//	• …
//	⚖️ <b>Priced in:</b> …
//	👀 <b>Watch:</b> …
//	<i>Score drivers — AI: medium · 2 more sources +8 · Google News (minor outlet) −4</i></blockquote>
//	<a href="…">Read article</a>
//	<i>Not investment advice — PreBell's rule-based suggestion.</i>
//
// All fields are plain text except Extra (HTML lines, e.g. the pick's price). The What to do / Stock
// check / Good time to buy lines come from internal/impact Advise (per recipient).
type NewsCard struct {
	Symbol     string
	Direction  string // positive / negative / neutral / mixed; "" = not analysed (a bare filing)
	Size       string // "medium (1–3%)"
	Headline   string
	Event      string // "Regulatory action / penalty"
	Kicker     string // optional first subtitle word, e.g. "News pick"
	Horizon    string // "next session"
	Confidence string // the AI's low / medium / high (shown only when there is no Score)
	Score      int    // PreBell confidence score 0–100 (0 = not scored)
	ScoreWhy   string // its top drivers
	Summary    string
	Why        []string
	PricedIn   string
	Watch      string
	Extra      []string // HTML lines after the quote (e.g. the pick's price)
	Action     string   // "HOLD", "ADD ON DIPS" … ("" = no advice)
	ActionWhy  string
	StockCheck string // "PreBell score 64/100 · Signal Wait · …"
	BuyQ       string // "Good time to buy" / "Good time to buy more"
	Buy        string // "Yes, looks attractive" / "Wait" / "Not now"
	BuyWhy     string
	Relation   string // "You hold PINELABS" / "On your review list" / "Market-wide pick"
	Source     string // display label ("Google News")
	URL        string
	When       string // "4 Dec, 12:58 am"
	Disclaimer string
}

// HTML renders the card (dynamic text escaped; rupee amounts tidied).
func (c NewsCard) HTML() string {
	esc := func(s string, n int) string { return Escape(Clip(Rupees(strings.TrimSpace(s)), n)) }

	icon := "📰"
	kicker := strings.TrimSpace(c.Kicker)
	if e, rest := stripIcon(kicker); e != "" {
		icon, kicker = e, rest
	} else if c.Direction == "" {
		icon = "📄"
	}
	title := c.Symbol
	if ev := strings.TrimSpace(c.Event); ev != "" && ev != "Other" {
		title += " · " + ev
	}
	var sub []string
	for _, s := range []string{kicker, c.Relation, c.Source, c.When} {
		if s = strings.TrimSpace(s); s != "" {
			sub = append(sub, s)
		}
	}
	top := Lines(Title(icon, title), Subtitle(strings.Join(sub, " · ")))

	var verdict []string
	if c.Direction != "" {
		t := ToneOfWord(c.Direction)
		imp := Escape(Cap(c.Direction)) + " " + t.Arrow()
		if s := strings.TrimSpace(c.Size); s != "" {
			imp += " · " + Escape(Cap(s))
		}
		line := t.Dot() + " Impact: <b>" + imp + "</b>"
		if h := strings.TrimSpace(c.Horizon); h != "" {
			line += " · " + Escape(Cap(h))
		}
		if cf := strings.TrimSpace(c.Confidence); cf != "" {
			line += " · Confidence " + Escape(Cap(strings.ToLower(cf)))
		}
		verdict = append(verdict, line)
	}
	if c.Score > 0 {
		verdict = append(verdict, fmt.Sprintf("🎯 Confidence score: <b>%d/100</b> %s", c.Score, ScoreDots(c.Score)))
	}
	if a := strings.TrimSpace(c.Action); a != "" {
		line := "👉 <b>What to do:</b> " + ActionTone(a).Dot() + " <b>" + Escape(a) + "</b>"
		if w := strings.TrimSpace(c.ActionWhy); w != "" {
			line += " — " + esc(w, 400)
		}
		verdict = append(verdict, line)
		if sc := strings.TrimSpace(c.StockCheck); sc != "" {
			verdict = append(verdict, "📊 <b>Stock check:</b> "+esc(sc, 400))
		}
		if b := strings.TrimSpace(c.Buy); b != "" {
			q := orDefault(strings.TrimSpace(c.BuyQ), "Good time to buy")
			line := "⏱️ <b>" + Escape(q) + "?</b> " + ActionTone(b).Dot() + " <b>" + Escape(b) + "</b>"
			if w := strings.TrimSpace(c.BuyWhy); w != "" {
				line += " — " + esc(w, 300)
			}
			verdict = append(verdict, line)
		}
	} else if c.Direction != "" && ((c.Score > 0 && c.Score < 40) || (c.Score == 0 && strings.EqualFold(c.Confidence, "low"))) {
		// without a What to do line the card still says it is only a heads-up
		verdict = append(verdict, "<i>🔅 Low confidence: a heads-up, not a call.</i>")
	}

	var quote []string
	why := c.Why
	summary := strings.TrimSpace(c.Summary)
	if summary == strings.TrimSpace(c.Headline) {
		summary = ""
	}
	if c.Direction != "" && summary == "" && len(why) > 0 { // the first reason stands in for a missing summary
		summary, why = strings.TrimSpace(why[0]), why[1:]
	}
	if summary != "" {
		if c.Direction != "" && c.Symbol != "" {
			quote = append(quote, "<b>Why it matters for "+Escape(c.Symbol)+":</b> "+esc(summary, 400))
		} else {
			quote = append(quote, esc(Cap(summary), 600))
		}
	}
	for i, w := range why {
		if i == 4 {
			break
		}
		if w = strings.TrimSpace(w); w != "" {
			quote = append(quote, Bullet(esc(Cap(w), 300)))
		}
	}
	if c.PricedIn != "" {
		quote = append(quote, "⚖️ <b>Priced in:</b> "+esc(Cap(c.PricedIn), 300))
	}
	if c.Watch != "" {
		quote = append(quote, "👀 <b>Watch:</b> "+esc(Cap(c.Watch), 300))
	}
	if c.Score > 0 && strings.TrimSpace(c.ScoreWhy) != "" {
		quote = append(quote, "<i>Score drivers — "+Escape(strings.TrimSpace(c.ScoreWhy))+"</i>")
	}
	verdict = append(verdict, Expandable(strings.Join(quote, "\n")))

	var tail []string
	tail = append(tail, c.Extra...)
	tail = append(tail, Link(c.URL, "Read article"))
	disc := c.Disclaimer
	if disc == "" && strings.TrimSpace(c.Action) != "" {
		disc = AdviceDisclaimer
	}
	if disc != "" {
		tail = append(tail, Footer(disc))
	}
	verdict = append(verdict, tail...)
	return Blocks(top, "<b>"+esc(c.Headline, 300)+"</b>", Lines(verdict...))
}

// ---------- digest lines (brief "Alerts for your brief") ----------

var (
	arrowSplitRe = regexp.MustCompile(`^(.*?)\s*([▲▼▬])\s*(.*)$`)
	signalRe     = regexp.MustCompile(`^(\S+): signal (.+?) → (.+)$`)
	navRe        = regexp.MustCompile(`^(.*) NAV ([+−-]?[\d.]+%)$`)
)

// stripIcon drops a leading emoji + space ("💼 Portfolio …" → "Portfolio …").
func stripIcon(s string) (icon, rest string) {
	s = strings.TrimSpace(s)
	if r, _ := utf8.DecodeRuneInString(s); r > unicode.MaxASCII && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
		if e, rest, ok := strings.Cut(s, " "); ok {
			return e, rest
		}
	}
	return "", s
}

func toneOfArrow(a string) Tone {
	switch a {
	case UpArrow:
		return ToneUp
	case DownArrow:
		return ToneDown
	}
	return ToneFlat
}

// impactWords: "Impact: positive · medium (1–3%) · today · confidence high" → direction, size.
func impactWords(lines []string) (dir, size string, ok bool) {
	for _, l := range lines {
		if rest, found := strings.CutPrefix(strings.TrimSpace(l), "Impact: "); found {
			parts := strings.Split(rest, " · ")
			dir = strings.ToLower(parts[0])
			if len(parts) > 1 {
				size = parts[1]
			}
			return dir, size, true
		}
	}
	return "", "", false
}

var genericIcons = []struct{ prefix, icon string }{
	{"Upcoming dividend", "💸"}, {"Allocation drift", "⚖️"}, {"Screener", "🔎"},
}

// DigestLine renders one digest alert_event as a single brief line (HTML) that leads with its tone:
// "🔴 <b>PINELABS</b> ▼ Pine Labs faces ₹73.31 cr tax demand · <i>negative, medium (1–3%)</i>",
// "🟢 <b>INFY</b> ▲ +5.20% today", "🟢 <b>TATAPOWER</b> ▲ <b>BUY</b> · Tata Power secures …".
// Lines with no direction keep an icon or a "• " bullet. Message / payload title / lines are plain text.
func DigestLine(kind, message string, payload []byte) string {
	var p Payload
	_ = json.Unmarshal(payload, &p)
	title := strings.TrimSpace(p.Title)
	lines := p.Lines
	if title == "" {
		ls := strings.Split(strings.TrimSpace(message), "\n")
		title, lines = ls[0], ls[1:]
	}
	first, score, act := "", 0, ""
	if len(lines) > 0 {
		first = strings.TrimSpace(lines[0])
	}
	for _, l := range lines {
		if v, _, ok := ParseConfidence(l); ok {
			score = v
		}
		if a, _, ok := ParseWhatToDo(l); ok {
			act = a
		}
	}
	tag := ConfidenceTag(score)
	actTag := ActionTag(act)
	clip := func(s string) string { return Escape(Clip(Rupees(s), 110)) }

	switch kind {
	case "news_impact", "filing":
		sym, _, _ := strings.Cut(title, " · ")
		if dir, size, ok := impactWords(lines); ok {
			t := ToneOfWord(dir)
			return Row(t, sym, clip(first), "<i>"+Escape(dir+", "+size)+"</i>", tag, actTag)
		}
		if actTag != "" {
			return "📄 <b>" + Escape(sym) + "</b> " + clip(first) + " · " + actTag
		}
		return "📄 <b>" + Escape(sym) + "</b> " + clip(first)
	case "news_pick":
		parts := strings.Split(title, " · ") // "News pick · SYM · BUY"
		if len(parts) == 3 {
			_, head, _ := strings.Cut(first, ": ")
			if head == "" {
				head = first
			}
			return CallRow(parts[1], parts[2], clip(head), tag)
		}
	case "signal_change":
		if m := signalRe.FindStringSubmatch(title); m != nil {
			return Row(ToneOfWord(m[3]), m[1], "Signal "+Escape(m[2])+" → <b>"+Escape(m[3])+"</b>", tag)
		}
	case "week52":
		sym, side, ok := strings.Cut(title, " at a new 52-week ")
		if ok {
			return Row(ToneOfWord(side), sym, "New 52-week "+Escape(side))
		}
	case "nav_drop":
		_, rest := stripIcon(title)
		if m := navRe.FindStringSubmatch(rest); m != nil {
			return Row(ToneDown, m[1], Escape(m[2]), "NAV drop")
		}
	case "premarket_outlook", "premarket":
		if rest, ok := strings.CutPrefix(title, "Pre-market outlook: "); ok {
			mood, why, _ := strings.Cut(rest, " — ")
			return Row(ToneOfWord(mood), "Pre-market outlook", Escape(mood), clip(why))
		}
	case "job_failure":
		return "🚨 " + Escape(title)
	}
	icon, rest := stripIcon(title)
	if m := arrowSplitRe.FindStringSubmatch(rest); m != nil && m[1] != "" { // "INFY ▲ +5.20% today"
		return Row(toneOfArrow(m[2]), m[1], Escape(m[3]))
	}
	if icon == "" {
		for _, g := range genericIcons {
			if strings.HasPrefix(rest, g.prefix) {
				icon = g.icon
			}
		}
	}
	text := rest
	if first != "" {
		text += " — " + first
	}
	if icon == "" {
		return Bullet(clip(text))
	}
	return icon + " " + clip(text)
}
