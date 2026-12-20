package premarket

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/shopspring/decimal"

	"prebell/api/internal/telegram"
)

// MaxTelegramLen keeps the outlook inside one Telegram message (4,096 UTF-16 units) with headroom.
const MaxTelegramLen = 3900

var moodLabel = map[string]string{"positive": "Positive", "negative": "Negative", "flat": "Flat"}

func u16(s string) int { return len(utf16.Encode([]rune(s))) }

func num0(f float64) string {
	return strings.TrimPrefix(telegram.INR(decimal.NewFromFloat(f), 0), "₹")
}

// GlobalBullets: "🟢 <b>GIFT Nifty</b> ▲ +0.42%", "• USD/INR <b>84.12</b>", "• US 10Y <b>4.21%</b>".
func GlobalBullets(cs []GlobalCue) []string {
	var out []string
	for _, c := range cs {
		switch c.Symbol {
		case "INR=X":
			out = append(out, telegram.Bullet(telegram.Escape(c.Label)+fmt.Sprintf(" <b>%.2f</b>", c.Close)))
		case "^TNX":
			out = append(out, telegram.Bullet(telegram.Escape(c.Label)+fmt.Sprintf(" <b>%.2f%%</b>", c.Close)))
		default:
			if c.ChangePct != nil {
				out = append(out, telegram.ChangeRow(c.Label, decimal.NewFromFloat(*c.ChangePct)))
			}
		}
	}
	return out
}

func levelList(ls []Level) string {
	var v []string
	for _, l := range ls {
		v = append(v, num0(l.Value))
	}
	return strings.Join(v, " / ")
}

// renderOpts are the shortening steps applied until the message fits.
type renderOpts struct {
	whyLen     int
	maxDrivers int
	maxStocks  int
	sectorWhy  bool
	noteLen    int
	scoreWhy   bool // the idea's score drivers under the line
}

// RenderTelegram formats the outlook (+ the user's portfolio note, may be nil) as Telegram HTML under
// MaxTelegramLen. All dynamic text is escaped; the disclaimer is always the last line.
func RenderTelegram(o *Outlook, note *PortfolioNote) string {
	steps := []renderOpts{
		{whyLen: 200, maxDrivers: 5, maxStocks: 6, sectorWhy: true, noteLen: 700, scoreWhy: true},
		{whyLen: 120, maxDrivers: 4, maxStocks: 6, sectorWhy: true, noteLen: 400, scoreWhy: true},
		{whyLen: 90, maxDrivers: 3, maxStocks: 5, sectorWhy: false, noteLen: 300},
		{whyLen: 60, maxDrivers: 3, maxStocks: 3, sectorWhy: false, noteLen: 200},
	}
	var s string
	for _, st := range steps {
		s = render(o, note, st)
		if u16(s) <= MaxTelegramLen {
			return s
		}
	}
	// Pathological input: hard cut the body, keep the disclaimer.
	tail := "\n\n<i>" + telegram.Escape(Disclaimer) + "</i>"
	body := strings.TrimSuffix(s, tail)
	parts := telegram.Split(body, MaxTelegramLen-u16(tail)-2)
	return parts[0] + "…" + tail
}

// render lays the outlook out (docs/telegram.md §8):
//
//	🌅 <b>Pre-market outlook</b>
//	<i>Fri, 4 Dec · Before the 9:15 am open</i>
//
//	🟢 <b>Mood</b> ▲ Positive
//	why …
//
//	🌍 <b>Global cues</b> · 📈 <b>Nifty 50</b> · 🔑 <b>Key drivers</b> ·
//	🏭 <b>Sectors to watch</b> (🟡 <b>Metals</b> ◆ Watch — why) ·
//	📋 <b>Stocks to watch</b> (🟢 <b>INFY</b> ▲ <b>BUY</b> · 🎯 68/100 — why, then the score's drivers) ·
//	💼 <b>Your portfolio</b> (expandable)
//
//	<i>disclaimer</i>
func render(o *Outlook, note *PortfolioNote, op renderOpts) string {
	esc := telegram.Escape
	sub := "Before the 9:15 am open"
	if d, err := time.Parse("2006-01-02", o.TradeDate); err == nil {
		sub = telegram.Day(d) + " · " + sub
	}
	blocks := []string{telegram.Lines(telegram.Title("🌅", "Pre-market outlook"), telegram.Subtitle(sub))}
	mood := telegram.Row(telegram.ToneOfWord(o.Mood), "Mood", esc(orWord(moodLabel[o.Mood], telegram.Cap(o.Mood), "Flat")))
	if o.MoodWhy != "" {
		mood += "\n" + esc(telegram.Cap(clip(o.MoodWhy, op.whyLen)))
	}
	blocks = append(blocks, mood, telegram.Section(telegram.Header("🌍", "Global cues"), GlobalBullets(o.Global)...))
	if n := o.Nifty; n != nil {
		last := telegram.Bullet("Last close <b>" + num0(n.LastClose) + "</b>")
		if n.ChangePct != nil {
			last = telegram.ChangeRow("Last close", decimal.NewFromFloat(*n.ChangePct), num0(n.LastClose))
		}
		lines := []string{last}
		if len(n.Support) > 0 {
			lines = append(lines, telegram.Bullet("Support "+esc(levelList(n.Support))))
		}
		if len(n.Resistance) > 0 {
			lines = append(lines, telegram.Bullet("Resistance "+esc(levelList(n.Resistance))))
		}
		blocks = append(blocks, telegram.Section(telegram.Header("📈", "Nifty 50"), lines...))
	}
	var drivers []string
	for i, d := range o.Drivers {
		if i >= op.maxDrivers {
			break
		}
		drivers = append(drivers, telegram.Bullet(esc(telegram.Cap(clip(d, op.whyLen)))))
	}
	blocks = append(blocks, telegram.Section(telegram.Header("🔑", "Key drivers"), drivers...))
	var sectors []string
	for _, s := range o.Sectors {
		line := telegram.Row(telegram.ToneOfWord(s.View), s.Sector, esc(telegram.Cap(s.View)))
		if op.sectorWhy && s.Why != "" {
			line += " — " + esc(clip(s.Why, op.whyLen))
		}
		sectors = append(sectors, line)
	}
	blocks = append(blocks, telegram.Section(telegram.Header("🏭", "Sectors to watch"), sectors...))
	var stocks []string
	for i, s := range o.Stocks {
		if i >= op.maxStocks {
			break
		}
		line := telegram.CallRow(s.Symbol, s.Call, telegram.ConfidenceTag(s.Score)) + " — " + esc(clip(s.Why, op.whyLen))
		if s.Score > 0 && op.scoreWhy && s.ScoreWhy != "" {
			line += "\n    <i>" + telegram.ScoreDots(s.Score) + " " + esc(s.ScoreWhy) + "</i>"
		}
		stocks = append(stocks, line)
	}
	blocks = append(blocks, telegram.Section(telegram.Header("📋", "Stocks to watch"), stocks...))
	if note != nil && note.Text != "" {
		blocks = append(blocks, telegram.Header("💼", "Your portfolio")+"\n"+telegram.Expandable(esc(clip(note.Text, op.noteLen))))
	}
	blocks = append(blocks, "<i>"+esc(Disclaimer)+"</i>")
	return telegram.Blocks(blocks...)
}

// orWord: the first non-empty word.
func orWord(ws ...string) string {
	for _, w := range ws {
		if strings.TrimSpace(w) != "" {
			return w
		}
	}
	return ""
}

// PlainTitle is the alert_event title / digest line.
func PlainTitle(o *Outlook) string {
	t := "Pre-market outlook: " + moodLabel[o.Mood]
	if o.MoodWhy != "" {
		t += " — " + clip(o.MoodWhy, 100)
	}
	return t
}
