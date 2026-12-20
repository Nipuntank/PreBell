package telegram

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

// MaxMessageLen is Telegram's per-message limit (counted in UTF-16 code units).
const MaxMessageLen = 4096

// Escape makes plain text safe for parse_mode HTML (only <, > and & need escaping).
func Escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// StripTags turns Telegram HTML back into plain text (fallback when Telegram rejects the markup).
func StripTags(s string) string { return html.UnescapeString(tagRe.ReplaceAllString(s, "")) }

func u16len(s string) int {
	n := 0
	for _, r := range s {
		n += len(utf16.Encode([]rune{r}))
	}
	return n
}

// Split cuts text into parts of at most limit UTF-16 units, preferring paragraph, then line, then
// word boundaries, never inside an HTML tag, an entity or a multi-byte character. Tags still open at a
// cut (a long <blockquote>, say) are closed at the end of the part and reopened at the start of the
// next, so every part is valid Telegram HTML on its own.
func Split(text string, limit int) []string {
	if limit <= 0 {
		limit = MaxMessageLen
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return []string{""}
	}
	var parts []string
	for u16len(text) > limit {
		budget := limit
		var part, rest string
		for {
			cut := prefixWithin(text, budget)
			head := text[:cut]
			at := -1
			for _, sep := range []string{"\n\n", "\n", " "} {
				if i := strings.LastIndex(head, sep); i > len(head)/3 {
					at = i
					break
				}
			}
			if at < 0 {
				at = cut
			}
			if a := safeCut(text, at); a > 0 {
				at = a
			}
			part = strings.TrimRight(text[:at], " \n")
			if part == "" { // pathological: a single tag longer than limit
				part, at = text[:cut], cut
			}
			open := openTags(part)
			part += closeTags(open)
			rest = strings.Join(open, "") + strings.TrimLeft(text[at:], " \n")
			if u16len(part) <= limit || budget < limit/2 {
				break
			}
			budget -= u16len(part) - limit + 16
		}
		parts = append(parts, part)
		text = rest
	}
	if text != "" {
		parts = append(parts, text)
	}
	return parts
}

// ---------- alert payload (docs/contracts.md §1) ----------

type Payload struct {
	Title   string   `json:"title"`
	Lines   []string `json:"lines"`
	Buttons []Button `json:"buttons"`
	URL     string   `json:"url"`
	// HTML (optional): a pre-rendered Telegram-HTML body (producer escapes its own text, e.g. the
	// pre-market outlook). When set it is sent as-is instead of title + lines; title stays the plain
	// digest line.
	HTML string `json:"html,omitempty"`
}

// Button.Action grammar (docs/telegram.md):
//
//	more:SYM    → "Full analysis" (agent; report:SYM is the same)   mute:SYM  → mute SYM alerts for 1 day
//	unstar:SYM  → remove from review list   star:SYM → add   url:/path or url:https://… → link button
//	open:SYM    → link to /company/SYM (open:/path also works)
type Button struct {
	Text   string `json:"text"`
	Action string `json:"action"`
}

// severityIcon prefixes generic alerts whose title has no emoji of its own. Critical is 🚨, not 🔴:
// red means "down" in every message.
var severityIcon = map[string]string{"critical": "🚨", "normal": "🔔", "digest": "🔔"}

// FormatAlert renders an alert_event for Telegram: HTML text + inline keyboard (nil when no buttons).
// Payload title/lines are plain text and get escaped; message is the fallback when payload is empty.
func FormatAlert(cfg Config, severity, message string, payloadJSON []byte) (string, *InlineKeyboardMarkup) {
	return FormatAlertKind(cfg, "", severity, message, payloadJSON)
}

// FormatAlertKind is FormatAlert knowing alert_event.kind: a pre-rendered payload.html is sent as-is;
// news_impact / filing alerts (plain title + lines from the impact processor) become a NewsCard,
// signal_change and job_failure get their own layouts, anything else the generic title + lines layout.
// The result always fits one Telegram message (FitHTML), so the buttons stay on it.
func FormatAlertKind(cfg Config, kind, severity, message string, payloadJSON []byte) (string, *InlineKeyboardMarkup) {
	var p Payload
	_ = json.Unmarshal(payloadJSON, &p)
	kb := Keyboard(cfg, p.Buttons, p.URL)
	if strings.TrimSpace(p.HTML) != "" {
		return FitHTML(p.HTML, MaxMessageLen), kb
	}
	title := strings.TrimSpace(p.Title)
	if title == "" && len(p.Lines) == 0 {
		lines := strings.Split(strings.TrimSpace(message), "\n")
		title, p.Lines = lines[0], lines[1:]
	}
	var text string
	switch {
	case (kind == "news_impact" || kind == "filing") && len(p.Lines) > 0:
		text = NewsCardFromLines(kind, title, p.Lines, p.URL).HTML()
	case kind == "signal_change" && signalRe.MatchString(title):
		text = formatSignal(title, p.Lines)
	case kind == "job_failure":
		text = formatJobFailure(title, p.Lines)
	default:
		text = formatGeneric(severity, title, p.Lines)
	}
	return FitHTML(text, MaxMessageLen), kb
}

func formatGeneric(severity, title string, lines []string) string {
	icon := severityIcon[severity]
	if e, rest := stripIcon(title); e != "" { // the title brings its own emoji (🎯, 💼, 🪙 …)
		icon, title = e, rest
	} else {
		for _, g := range genericIcons {
			if strings.HasPrefix(title, g.prefix) {
				icon = g.icon
			}
		}
	}
	var body []string
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			body = append(body, Escape(l))
		}
	}
	if len(body) > 1 { // several facts read better as bullets
		for i, l := range body {
			if !strings.HasPrefix(l, "• ") && !strings.HasPrefix(l, "…") {
				body[i] = Bullet(l)
			}
		}
	}
	return Blocks(Title(icon, title), strings.Join(body, "\n"))
}

// formatSignal: Phase 5 signal_change (jobs/…/signals.py: title "SYM: signal Hold → Buy", reason
// lines, "Buy zone …", "Main risk: …"):
//
//	🟢 <b>INFY</b> ▲ Signal Hold → <b>Buy</b>
//	<i>Signal change</i>
//
//	🎯 <b>Confidence 64/100</b> ●●●○○
//	<i>rule-based signal · PreBell score 68/100 +7 · Buy signals (3m) right 53% (n=739) +2</i>
//
//	• reason …
//	📍 Buy zone ₹1,500–₹1,560 (price ₹1,580.00)
//	⚠️ <b>Main risk:</b> …
func formatSignal(title string, lines []string) string {
	m := signalRe.FindStringSubmatch(title)
	head := Row(ToneOfWord(m[3]), m[1], "Signal "+Escape(m[2])+" → <b>"+Escape(m[3])+"</b>")
	var body, tail []string
	conf := ""
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if v, why, ok := ParseConfidence(l); ok {
			conf = Confidence(v, why)
			continue
		}
		switch {
		case l == "":
		case strings.HasPrefix(l, "Buy zone "):
			tail = append(tail, "📍 "+Escape(l))
		case strings.HasPrefix(l, "Main risk: "):
			tail = append(tail, "⚠️ <b>Main risk:</b> "+Escape(Cap(strings.TrimPrefix(l, "Main risk: "))))
		default:
			body = append(body, Bullet(Escape(Clip(Cap(strings.TrimPrefix(l, "• ")), 300))))
		}
	}
	return Blocks(Lines(head, Subtitle("Signal change")), conf, strings.Join(body, "\n"), strings.Join(tail, "\n"))
}

// "• bhavcopy (go) 3 Dec 18:05 — timeout" (notify.FormatFailures).
var failureRe = regexp.MustCompile(`^• (\S+) \(([^)]*)\)\s*(.*?) — (.*)$`)

// formatJobFailure: the admin's job-failure notice (notify.FormatFailures):
//
//	🚨 <b>PreBell: 2 jobs failed</b>
//	<i>Admin notice · see job_run for details</i>
//
//	❌ <b>bhavcopy</b> · go · 3 Dec 18:05
//	<code>timeout after 30s</code>
func formatJobFailure(title string, lines []string) string {
	_, title = stripIcon(title)
	var body []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if m := failureRe.FindStringSubmatch(l); m != nil {
			row := "❌ <b>" + Escape(m[1]) + "</b>"
			for _, s := range []string{m[2], m[3]} {
				if s = strings.TrimSpace(s); s != "" {
					row += " · " + Escape(s)
				}
			}
			if e := strings.TrimSpace(m[4]); e != "" {
				row += "\n<code>" + Escape(Clip(e, 300)) + "</code>"
			}
			body = append(body, row)
			continue
		}
		body = append(body, "<i>"+Escape(l)+"</i>")
	}
	return Blocks(Lines(Title("🚨", title), Subtitle("Admin notice · see job_run for details")), strings.Join(body, "\n"))
}

// NewsCardFromLines reads an impact-processor alert (internal/impact BuildAlert: title "SYM · Event",
// lines = headline, "Impact: dir · size · horizon · confidence c", "Confidence: N/100 — …", "What to do: X — …",
// "Stock check: …", "Good time to buy[ more]: V — …", summary, "• why"…, "Priced in: …",
// "Watch: …", "You hold SYM · source, 2 Jan 15:04 IST") back into a NewsCard. Rows queued before a
// format change render in the current style because the card is built at send time.
func NewsCardFromLines(kind, title string, lines []string, url string) NewsCard {
	c := NewsCard{URL: url}
	c.Symbol, c.Event, _ = strings.Cut(title, " · ")
	lines = append([]string(nil), lines...)
	if n := len(lines); n > 1 && strings.HasSuffix(strings.TrimSpace(lines[n-1]), " IST") {
		c.Relation, c.Source, c.When = newsMeta(lines[n-1])
		lines = lines[:n-1]
	}
	c.Headline = strings.TrimSpace(lines[0])
	var extra []string
	for _, l := range lines[1:] {
		l = strings.TrimSpace(l)
		if v, why, ok := ParseConfidence(l); ok {
			c.Score, c.ScoreWhy = v, why
			continue
		}
		if a, why, ok := ParseWhatToDo(l); ok {
			c.Action, c.ActionWhy = a, why
			continue
		}
		if q, v, why, ok := ParseBuyTime(l); ok {
			c.BuyQ, c.Buy, c.BuyWhy = q, v, why
			continue
		}
		switch {
		case l == "":
		case strings.HasPrefix(l, "Stock check: "):
			c.StockCheck = strings.TrimPrefix(l, "Stock check: ")
		case strings.HasPrefix(l, "Impact: ") && c.Direction == "":
			parts := strings.Split(strings.TrimPrefix(l, "Impact: "), " · ")
			for len(parts) < 4 {
				parts = append(parts, "")
			}
			c.Direction, c.Size, c.Horizon = strings.ToLower(parts[0]), parts[1], strings.ToLower(parts[2])
			c.Confidence = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(parts[3]), "confidence"))
		case strings.HasPrefix(l, "• "):
			c.Why = append(c.Why, strings.TrimPrefix(l, "• "))
		case strings.HasPrefix(l, "Priced in: "):
			c.PricedIn = strings.TrimPrefix(l, "Priced in: ")
		case strings.HasPrefix(l, "Watch: "):
			c.Watch = strings.TrimPrefix(l, "Watch: ")
		default:
			extra = append(extra, l)
		}
	}
	c.Summary = strings.Join(extra, "\n")
	if kind == "filing" && c.Source == "" {
		c.Source = "Filing"
	}
	return c
}

// newsMeta: "You hold LT · bs, 3 Dec 18:35 IST" → "You hold LT", "Business Standard", "3 Dec, 6:35 pm".
func newsMeta(s string) (rel, src, when string) {
	s = strings.TrimSuffix(strings.TrimSpace(s), " IST")
	i := strings.LastIndex(s, " · ")
	if i < 0 {
		return s, "", ""
	}
	rel, rest := s[:i], s[i+len(" · "):]
	j := strings.LastIndex(rest, ", ")
	if j < 0 {
		return rel, SourceLabel(rest), ""
	}
	src, when = rest[:j], rest[j+2:]
	if base, ok := strings.CutSuffix(src, " filing"); ok {
		src = SourceLabel(base) + " filing"
	} else {
		src = SourceLabel(src)
	}
	if t, err := time.Parse("2 Jan 15:04", when); err == nil {
		when = When(t)
	}
	return rel, src, when
}

// Keyboard builds inline buttons from payload buttons (two per row). URL buttons are dropped when the
// website has no public URL; an extra "Open on website" button is added for payload.url.
func Keyboard(cfg Config, buttons []Button, openURL string) *InlineKeyboardMarkup {
	var btns []InlineKeyboardButton
	hasURL := false
	for _, bt := range buttons {
		if bt.Text == "" || bt.Action == "" {
			continue
		}
		kind, arg := ParseAction(bt.Action)
		switch kind {
		case "url", "open":
			if kind == "open" && !strings.Contains(arg, "/") { // "open:INFY" → the company page
				arg = "/company/" + strings.ToUpper(arg)
			}
			if u := cfg.WebURL(arg); u != "" {
				btns = append(btns, InlineKeyboardButton{Text: bt.Text, URL: u})
				hasURL = true
			}
		default:
			if len(bt.Action) <= 64 { // Telegram callback_data limit
				btns = append(btns, InlineKeyboardButton{Text: bt.Text, CallbackData: bt.Action})
			}
		}
	}
	if openURL != "" && !hasURL {
		if u := cfg.WebURL(openURL); u != "" {
			btns = append(btns, InlineKeyboardButton{Text: "Open on website", URL: u})
		}
	}
	if len(btns) == 0 {
		return nil
	}
	m := &InlineKeyboardMarkup{}
	for i := 0; i < len(btns); i += 2 {
		end := min(i+2, len(btns))
		m.InlineKeyboard = append(m.InlineKeyboard, btns[i:end])
	}
	return m
}

// ParseAction splits "kind:arg" (callback data / payload button action). Symbols are upper-cased.
func ParseAction(s string) (kind, arg string) {
	kind, arg, _ = strings.Cut(strings.TrimSpace(s), ":")
	kind = strings.ToLower(strings.TrimSpace(kind))
	arg = strings.TrimSpace(arg)
	switch kind {
	case "more", "report", "mute", "unstar", "star", "quote":
		arg = strings.ToUpper(arg)
	}
	return kind, arg
}

// StockButtons is the standard keyboard for a stock alert (§10.4).
func StockButtons(symbol string, starred bool) []Button {
	bs := []Button{{Text: "Full analysis", Action: "more:" + symbol}, {Text: "Open on website", Action: "url:/company/" + symbol},
		{Text: "Mute " + symbol + " 1 day", Action: "mute:" + symbol}}
	if starred {
		bs = append(bs, Button{Text: "Unstar", Action: "unstar:" + symbol})
	}
	return bs
}
