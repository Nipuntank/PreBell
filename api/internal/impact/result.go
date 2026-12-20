package impact

import (
	"encoding/json"
	"fmt"
	"strings"

	"prebell/api/internal/news"
)

// Analysis is the AI analyst's output: the §11.2 impact fields plus the summary / importance /
// event type the analyst also decides. Field values are exactly the news_impact check-constraint values.
type Analysis struct {
	Summary         string   `json:"summary"`
	Importance      int      `json:"importance"`
	EventType       string   `json:"event_type"`
	Sentiment       string   `json:"sentiment"`
	Direction       string   `json:"direction"`
	Size            string   `json:"size"`
	Horizon         string   `json:"horizon"`
	Confidence      string   `json:"confidence"`
	Why             []string `json:"why"`
	AlreadyPricedIn string   `json:"already_priced_in"`
	WatchNext       string   `json:"watch_next"`
	ActionHint      string   `json:"action_hint"`
	// Score is PreBell's own confidence score (confidence.go), not part of the model's answer.
	Score *Score `json:"-"`
}

var (
	directions  = []string{"positive", "negative", "neutral", "mixed"}
	sizes       = []string{"small", "medium", "large"}
	horizons    = []string{"today", "next_session", "weeks", "long_term"}
	confidences = []string{"low", "medium", "high"}
	actionHints = []string{"no_action", "review", "consider_adding", "consider_trimming"}
)

func eventTypes() []string {
	out := make([]string, 0, len(news.Events))
	for k := range news.Events {
		out = append(out, k)
	}
	// deterministic order for the schema (prompt caching / tests)
	sortStrings(out)
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// Schema is the JSON schema sent as output_config.format (structured outputs).
func Schema() json.RawMessage {
	enum := func(v []string) map[string]any { return map[string]any{"type": "string", "enum": v} }
	s := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary":           map[string]any{"type": "string", "description": "1–2 sentences, plain English, with the key number"},
			"importance":        map[string]any{"type": "integer", "description": "1 (trivial) to 5 (thesis-changing)"},
			"event_type":        enum(eventTypes()),
			"sentiment":         enum(directions),
			"direction":         enum(directions),
			"size":              enum(sizes),
			"horizon":           enum(horizons),
			"confidence":        enum(confidences),
			"why":               map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "2–3 short bullets with numbers"},
			"already_priced_in": map[string]any{"type": "string"},
			"watch_next":        map[string]any{"type": "string"},
			"action_hint":       enum(actionHints),
		},
		"required": []string{"summary", "importance", "event_type", "sentiment", "direction", "size", "horizon",
			"confidence", "why", "already_priced_in", "watch_next", "action_hint"},
		"additionalProperties": false,
	}
	b, _ := json.Marshal(s)
	return b
}

func oneOf(v string, set []string) bool {
	for _, x := range set {
		if v == x {
			return true
		}
	}
	return false
}

// Validate checks every field against the allowed values (the DB check constraints) and trims the
// free text. It is applied to every AI reply before it is stored.
func (a *Analysis) Validate() error {
	a.Direction, a.Size, a.Horizon = strings.ToLower(strings.TrimSpace(a.Direction)), strings.ToLower(strings.TrimSpace(a.Size)), strings.ToLower(strings.TrimSpace(a.Horizon))
	a.Confidence, a.ActionHint = strings.ToLower(strings.TrimSpace(a.Confidence)), strings.ToLower(strings.TrimSpace(a.ActionHint))
	a.Sentiment = strings.ToLower(strings.TrimSpace(a.Sentiment))
	switch {
	case !oneOf(a.Direction, directions):
		return fmt.Errorf("direction %q", a.Direction)
	case !oneOf(a.Size, sizes):
		return fmt.Errorf("size %q", a.Size)
	case !oneOf(a.Horizon, horizons):
		return fmt.Errorf("horizon %q", a.Horizon)
	case !oneOf(a.Confidence, confidences):
		return fmt.Errorf("confidence %q", a.Confidence)
	case !oneOf(a.ActionHint, actionHints):
		return fmt.Errorf("action_hint %q", a.ActionHint)
	case a.Importance < 1 || a.Importance > 5:
		return fmt.Errorf("importance %d", a.Importance)
	case strings.TrimSpace(a.Summary) == "":
		return fmt.Errorf("empty summary")
	}
	if !oneOf(a.Sentiment, directions) {
		a.Sentiment = a.Direction
	}
	if _, ok := news.Events[a.EventType]; !ok {
		a.EventType = news.EvOther
	}
	var why []string
	for _, w := range a.Why {
		if w = strings.TrimSpace(w); w != "" {
			why = append(why, clip(w, 240))
		}
	}
	if len(why) == 0 {
		return fmt.Errorf("why is empty")
	}
	if len(why) > 3 {
		why = why[:3]
	}
	a.Why = why
	a.Summary = clip(strings.TrimSpace(a.Summary), 600)
	a.AlreadyPricedIn = clip(strings.TrimSpace(a.AlreadyPricedIn), 300)
	a.WatchNext = clip(strings.TrimSpace(a.WatchNext), 300)
	return nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// SizeLabel renders size with its % band (§11.2).
func SizeLabel(size string) string {
	switch size {
	case "small":
		return "small (<1%)"
	case "medium":
		return "medium (1–3%)"
	case "large":
		return "large (>3%)"
	}
	return size
}

// HorizonLabel renders a horizon for people.
func HorizonLabel(h string) string {
	switch h {
	case "today":
		return "today"
	case "next_session":
		return "next session"
	case "weeks":
		return "next few weeks"
	case "long_term":
		return "long term"
	}
	return h
}
