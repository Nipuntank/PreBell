package premarket

import (
	"fmt"
	"sort"
	"strings"

	"prebell/api/internal/db"
)

// Exposure is one listed-stock holding valued at the last close.
type Exposure struct {
	Symbol string
	Name   string
	Sector string
	Value  float64
}

// ExposureFromRows converts the sqlc rows.
func ExposureFromRows(rows []db.UserStockExposureRow) []Exposure {
	out := make([]Exposure, 0, len(rows))
	for _, r := range rows {
		v, _ := r.Value.Float64()
		out = append(out, Exposure{Symbol: r.Symbol, Name: r.Name, Sector: r.Sector, Value: v})
	}
	return out
}

// PortfolioNote is the per-user "your portfolio" paragraph (stored in market_outlook_user.content).
type PortfolioNote struct {
	Text    string        `json:"text"`
	Exposed []ExposedLine `json:"exposed"`
}

type ExposedLine struct {
	Symbol    string   `json:"symbol"`
	WeightPct float64  `json:"weightPct"`
	Reasons   []string `json:"reasons"`
}

func sectorMatch(a, b string) bool {
	a, b = lower(a), lower(b)
	if a == "" || b == "" {
		return false
	}
	return a == b || strings.Contains(a, b) || strings.Contains(b, a)
}

var callLabel = map[string]string{"buy": "Buy idea", "watch": "on watch", "avoid": "Avoid flag"}

// BuildPortfolioNote relates the user's stock holdings to today's outlook in code (no AI): holdings
// among the stocks to watch, in the sectors to watch, with overnight news, or with an event today; plus
// the largest sector weight. Returns nil when the user holds no listed stocks.
func BuildPortfolioNote(o *Outlook, ex []Exposure) *PortfolioNote {
	total := 0.0
	for _, e := range ex {
		total += e.Value
	}
	if len(ex) == 0 || total <= 0 {
		return nil
	}
	w := func(v float64) float64 { return r2(v / total * 100) }
	ideas := map[string]StockIdea{}
	for _, s := range o.Stocks {
		ideas[s.Symbol] = s
	}
	news := map[string]bool{}
	for _, s := range o.NewsSymbols {
		news[s] = true
	}
	note := &PortfolioNote{}
	var watchParts, newsParts, eventParts []string
	for _, e := range ex {
		var reasons []string
		if s, ok := ideas[e.Symbol]; ok {
			reasons = append(reasons, "in today's stocks to watch ("+callLabel[s.Call]+")")
			watchParts = append(watchParts, fmt.Sprintf("%s (%.0f%%, %s)", e.Symbol, w(e.Value), callLabel[s.Call]))
		} else if news[e.Symbol] {
			reasons = append(reasons, "overnight news")
			newsParts = append(newsParts, e.Symbol)
		}
		if t, ok := o.EventSymbols[e.Symbol]; ok {
			reasons = append(reasons, t)
			eventParts = append(eventParts, e.Symbol)
		}
		for _, sv := range o.Sectors {
			if sectorMatch(e.Sector, sv.Sector) {
				reasons = append(reasons, "sector "+sv.Sector+" ("+sv.View+")")
				break
			}
		}
		if len(reasons) > 0 {
			note.Exposed = append(note.Exposed, ExposedLine{Symbol: e.Symbol, WeightPct: w(e.Value), Reasons: reasons})
		}
	}

	bySector := map[string]float64{}
	for _, e := range ex {
		s := e.Sector
		if s == "" {
			s = "Unclassified"
		}
		bySector[s] += e.Value
	}
	var secParts []string
	for _, sv := range o.Sectors {
		sum := 0.0
		for name, v := range bySector {
			if sectorMatch(name, sv.Sector) {
				sum += v
			}
		}
		if sum > 0 {
			secParts = append(secParts, fmt.Sprintf("%s %.0f%% (%s)", sv.Sector, w(sum), sv.View))
		}
	}
	type kv struct {
		k string
		v float64
	}
	var secs []kv
	for k, v := range bySector {
		secs = append(secs, kv{k, v})
	}
	sort.Slice(secs, func(i, j int) bool {
		if secs[i].v != secs[j].v {
			return secs[i].v > secs[j].v
		}
		return secs[i].k < secs[j].k
	})

	var sb []string
	if len(watchParts) > 0 {
		sb = append(sb, "In today's stocks to watch: "+strings.Join(limit(watchParts, 4), ", ")+".")
	}
	if len(secParts) > 0 {
		sb = append(sb, "Sectors in focus you hold: "+strings.Join(secParts, ", ")+".")
	}
	if len(newsParts) > 0 {
		sb = append(sb, "Overnight news on "+strings.Join(limit(newsParts, 5), ", ")+".")
	}
	if len(eventParts) > 0 {
		sb = append(sb, "Results/ex-dates today: "+strings.Join(limit(eventParts, 5), ", ")+".")
	}
	if len(sb) == 0 {
		sb = append(sb, "None of your stocks are in today's drivers.")
	}
	sb = append(sb, fmt.Sprintf("Largest sector: %s at %.0f%% of your stocks.", secs[0].k, w(secs[0].v)))
	note.Text = strings.Join(sb, " ")
	return note
}

func limit(xs []string, n int) []string {
	if len(xs) <= n {
		return xs
	}
	return append(append([]string{}, xs[:n]...), fmt.Sprintf("+%d more", len(xs)-n))
}
