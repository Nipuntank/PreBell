package premarket

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"prebell/api/internal/llm"
)

// Disclaimer ends every outlook (website card and Telegram).
const Disclaimer = "Ideas to check, not advice. Signals are not yet validated."

// ModelOut is what the model returns (JSON).
type ModelOut struct {
	Mood       string       `json:"mood"`
	MoodWhy    string       `json:"mood_why"`
	Drivers    []string     `json:"drivers"`
	Support    []string     `json:"support_levels"`    // keys from nifty_levels
	Resistance []string     `json:"resistance_levels"` // keys from nifty_levels
	LevelsNote string       `json:"levels_note"`
	Sectors    []SectorView `json:"sectors_to_watch"`
	Stocks     []ModelStock `json:"stocks_to_watch"`
}

type ModelStock struct {
	Symbol  string `json:"symbol"`
	Call    string `json:"call"`
	Why     string `json:"why"`
	NewsRef string `json:"news_ref"`
}

type SectorView struct {
	Sector string `json:"sector"`
	View   string `json:"view"` // positive | negative | watch
	Why    string `json:"why"`
}

// Outlook is the validated result stored in market_outlook.content and served to the website.
type Outlook struct {
	TradeDate string       `json:"tradeDate"`
	Mood      string       `json:"mood"` // positive | negative | flat
	MoodWhy   string       `json:"moodWhy"`
	Drivers   []string     `json:"drivers"`
	Nifty     *NiftyView   `json:"nifty,omitempty"`
	Global    []GlobalCue  `json:"global"`
	Sectors   []SectorView `json:"sectors"`
	Stocks    []StockIdea  `json:"stocks"`
	// For the code-only portfolio paragraph (also used by /premarket for users linked after 08:40).
	NewsSymbols  []string          `json:"newsSymbols,omitempty"`
	EventSymbols map[string]string `json:"eventSymbols,omitempty"`
	Disclaimer   string            `json:"disclaimer"`
}

type NiftyView struct {
	LastClose  float64  `json:"lastClose"`
	LastDate   string   `json:"lastDate"`
	ChangePct  *float64 `json:"changePct,omitempty"`
	Trend      string   `json:"trend"`
	Support    []Level  `json:"support"`
	Resistance []Level  `json:"resistance"`
	Note       string   `json:"note,omitempty"`
}

type StockIdea struct {
	Symbol    string `json:"symbol"`
	Name      string `json:"name,omitempty"`
	Call      string `json:"call"` // buy | watch | avoid
	Why       string `json:"why"`
	NewsRef   string `json:"newsRef,omitempty"` // news:123 | filing:45
	NewsKind  string `json:"newsKind,omitempty"`
	NewsID    int64  `json:"newsId,omitempty"`
	NewsTitle string `json:"newsTitle,omitempty"`
	NewsURL   string `json:"newsUrl,omitempty"`
	// PreBell confidence score 0–100 for the call (impact.ConfidenceScore, set by the job; 0 = none).
	Score    int    `json:"score,omitempty"`
	ScoreWhy string `json:"scoreWhy,omitempty"`
}

// SystemPrompt is the outlook analyst's instructions.
const SystemPrompt = `You write a short pre-market outlook for Indian equities (NSE), for a private investor, before the 09:15 IST open.
You get ONE JSON data pack. Use only facts and numbers from it; never invent numbers, levels, tickers or news. Cite dates for stale data.

Return ONLY a JSON object with these fields:
- "mood": "positive" | "negative" | "flat" — the likely tone at the open.
- "mood_why": one short line (<= 140 chars) with the main reason, using pack numbers (e.g. GIFT Nifty change).
- "drivers": 2–5 short bullets (<= 160 chars each): global cues, FII/DII, index trend, big overnight news, events, holidays.
- "support_levels": 1–3 KEYS from nifty_levels that sit BELOW the Nifty last close (nearest first).
- "resistance_levels": 1–3 KEYS from nifty_levels that sit ABOVE the Nifty last close (nearest first).
- "levels_note": one short line on how the levels relate (optional, may be "").
- "sectors_to_watch": 0–4 items {"sector": name exactly as in sector_moves or news sectors, "view": "positive"|"negative"|"watch", "why": short}.
- "stocks_to_watch": 3–6 items {"symbol": a symbol from overnight_news or todays_events, "call": "buy"|"watch"|"avoid",
  "why": <= 160 chars with the fact behind it, "news_ref": the "ref" of the overnight_news item it comes from, or "" for an event}.
  Prefer stocks with an impact row of medium/large size. "buy" only with a clear positive catalyst and medium/high confidence;
  "avoid" for clear negatives; otherwise "watch". If fewer than 3 stocks have real news, return fewer.
No prose outside the JSON. These are ideas to check, not advice.`

// UserPrompt renders the data pack.
func UserPrompt(p *Pack) string {
	b, _ := json.MarshalIndent(p, "", " ")
	return "Data pack for the session on " + p.TradeDate + " (IST):\n" + string(b)
}

// ErrBadOutput: the model's JSON failed validation (no usable mood / drivers).
var ErrBadOutput = errors.New("premarket: model output failed validation")

// Parse decodes the model's reply (fences/prose tolerated) into ModelOut.
func Parse(text string) (ModelOut, error) {
	var m ModelOut
	if err := llm.DecodeJSON(text, &m); err != nil {
		return ModelOut{}, fmt.Errorf("%w: %v", ErrBadOutput, err)
	}
	return m, nil
}

func lower(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// Finalize validates the model output against the pack: unknown level keys, symbols and news refs are
// dropped (never trusted), levels are mapped to the computed values and must sit on the right side of
// the last close, and text is clipped. Missing levels fall back to the nearest computed ones.
func Finalize(m ModelOut, p *Pack) (Outlook, error) {
	o := Outlook{TradeDate: p.TradeDate, Global: p.Global, Disclaimer: Disclaimer, EventSymbols: map[string]string{}}
	switch lower(m.Mood) {
	case "positive", "bullish":
		o.Mood = "positive"
	case "negative", "bearish":
		o.Mood = "negative"
	case "flat", "neutral", "mixed", "sideways":
		o.Mood = "flat"
	default:
		return Outlook{}, fmt.Errorf("%w: mood %q", ErrBadOutput, m.Mood)
	}
	o.MoodWhy = clip(m.MoodWhy, 160)
	for _, d := range m.Drivers {
		if d = clip(d, 200); d != "" && len(o.Drivers) < 5 {
			o.Drivers = append(o.Drivers, d)
		}
	}
	if len(o.Drivers) == 0 {
		return Outlook{}, fmt.Errorf("%w: no drivers", ErrBadOutput)
	}

	// Nifty levels: keys → computed values.
	for _, ix := range p.Indices {
		if ix.Code != "NIFTY50" {
			continue
		}
		nv := &NiftyView{LastClose: ix.LastClose, LastDate: ix.LastDate, ChangePct: ix.Change1D, Trend: ix.Trend, Note: clip(m.LevelsNote, 160)}
		nv.Support, nv.Resistance = PickLevels(p.NiftyLevels, ix.LastClose, m.Support, m.Resistance)
		o.Nifty = nv
	}

	// Sectors: free text names are allowed only if they appear in the pack.
	known := map[string]string{}
	if p.Sectors != nil {
		for _, s := range append(append([]SectorMove{}, p.Sectors.Best...), p.Sectors.Worst...) {
			known[lower(s.Sector)] = s.Sector
		}
	}
	for _, n := range p.News {
		for _, s := range n.Sectors {
			known[lower(s)] = s
		}
	}
	seenSec := map[string]bool{}
	for _, s := range m.Sectors {
		name, ok := known[lower(s.Sector)]
		if !ok || seenSec[name] || len(o.Sectors) >= 4 {
			continue
		}
		seenSec[name] = true
		v := lower(s.View)
		if v != "positive" && v != "negative" {
			v = "watch"
		}
		o.Sectors = append(o.Sectors, SectorView{Sector: name, View: v, Why: clip(s.Why, 160)})
	}

	// Stocks: only symbols/refs from the pack.
	refs := map[string]NewsRef{}
	symRef := map[string]string{} // symbol → first (most relevant) ref mentioning it
	newsSyms := map[string]bool{}
	for _, n := range p.News {
		refs[n.Ref] = n
		for _, s := range n.Symbols {
			newsSyms[s] = true
			if _, ok := symRef[s]; !ok {
				symRef[s] = n.Ref
			}
		}
	}
	names := map[string]string{}
	for _, e := range p.Events {
		o.EventSymbols[e.Symbol] = e.Text
		names[e.Symbol] = e.Name
	}
	for s := range newsSyms {
		o.NewsSymbols = append(o.NewsSymbols, s)
	}
	sort.Strings(o.NewsSymbols)
	seen := map[string]bool{}
	for _, s := range m.Stocks {
		sym := strings.ToUpper(strings.TrimSpace(s.Symbol))
		_, isEvent := o.EventSymbols[sym]
		if sym == "" || seen[sym] || (!newsSyms[sym] && !isEvent) || len(o.Stocks) >= 6 {
			continue
		}
		call := lower(s.Call)
		if call != "buy" && call != "avoid" {
			call = "watch"
		}
		idea := StockIdea{Symbol: sym, Name: names[sym], Call: call, Why: clip(s.Why, 200)}
		ref := strings.TrimSpace(s.NewsRef)
		if n, ok := refs[ref]; !ok || !contains(n.Symbols, sym) {
			ref = symRef[sym] // invented or mismatched ref → the pack's own item for this symbol (or none)
		}
		if n, ok := refs[ref]; ok {
			kind, id, _ := strings.Cut(ref, ":")
			idea.NewsRef, idea.NewsKind, idea.NewsTitle, idea.NewsURL = ref, kind, n.Title, n.URL
			idea.NewsID, _ = strconv.ParseInt(id, 10, 64)
		}
		if idea.Why == "" {
			continue
		}
		seen[sym] = true
		o.Stocks = append(o.Stocks, idea)
	}
	return o, nil
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// PickLevels maps the model's keys to computed levels: supports strictly below last, resistances
// strictly above, nearest first, max 3, no duplicate values. Unknown keys are ignored. When the model
// gave no usable key on a side, the two nearest computed levels on that side are used instead.
func PickLevels(levels []Level, last float64, supKeys, resKeys []string) (sup, res []Level) {
	byKey := map[string]Level{}
	for _, l := range levels {
		byKey[l.Key] = l
	}
	pick := func(keys []string, below bool) []Level {
		var out []Level
		seen := map[float64]bool{}
		for _, k := range keys {
			l, ok := byKey[lower(k)]
			if !ok || seen[l.Value] || (below && l.Value >= last) || (!below && l.Value <= last) {
				continue
			}
			seen[l.Value] = true
			out = append(out, l)
		}
		limit := 3
		if len(out) == 0 {
			limit = 2 // fallback: the two nearest computed levels
			for _, l := range levels {
				if !seen[l.Value] && ((below && l.Value < last) || (!below && l.Value > last)) {
					seen[l.Value] = true
					out = append(out, l)
				}
			}
		}
		sort.SliceStable(out, func(i, j int) bool {
			if below {
				return out[i].Value > out[j].Value
			}
			return out[i].Value < out[j].Value
		})
		if len(out) > limit {
			out = out[:limit]
		}
		return out
	}
	return pick(supKeys, true), pick(resKeys, false)
}
