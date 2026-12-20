// Package newspicks finds market-wide "news picks" (Phase 7 add-on): news / filings on ANY liquid listed
// stock — not only the ones a user holds or starred — that the existing impact analyst calls material.
//
//	code pre-filter (event type, importance, liquidity, one story per stock per day, BSE copy of an NSE
//	filing) → daily AI cap (default 25 analyses) → impact.Analyst (ModelFast) → news_impact row (shared;
//	scored next session by the impact_check job) → material? (size medium/large, confidence ≥ medium,
//	direction not neutral) → news_pick (Buy / Watch / Avoid by code rule, price_at_pick) → alert_event for
//	opted-in users (max 5 a day each; never to holders/starrers, who get the regular impact alert).
package newspicks

import (
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/impact"
	"prebell/api/internal/news"
)

// Config holds the cost and noise controls.
type Config struct {
	DailyCap     int           // AI analyses per IST day for picks (NEWS_PICKS_DAILY_CAP, default 25)
	PerRun       int           // AI analyses per cron tick (keeps one tick short), default 5
	PerUserDaily int           // pick alerts per user per IST day, default 5
	MaxAge       time.Duration // stories older than this are not screened, default 18h
}

func DefaultConfig() Config {
	return Config{DailyCap: 25, PerRun: 5, PerUserDaily: 5, MaxAge: 18 * time.Hour}
}

// ConfigFromEnv: NEWS_PICKS_DAILY_CAP overrides the daily AI cap (0 switches picks off).
func ConfigFromEnv() Config {
	c := DefaultConfig()
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("NEWS_PICKS_DAILY_CAP"))); err == nil && v >= 0 {
		c.DailyCap = v
	}
	return c
}

// pickEvents: event types worth a market-wide idea, with the minimum rule importance. Price-neutral
// or routine events (dividend, bonus, split, AGM, board-meeting notices, "other") never qualify.
var pickEvents = map[string]int{
	news.EvResults:        3,
	news.EvOrderWin:       3,
	news.EvMergerAcq:      3,
	news.EvDemerger:       3,
	news.EvRegulatory:     3,
	news.EvBuyback:        3,
	news.EvPledge:         3,
	news.EvPromoterSell:   3,
	news.EvPromoterBuy:    3,
	news.EvRating:         3,
	news.EvMgmtChange:     3,
	news.EvAuditorChange:  3,
	news.EvBlockDeal:      3,
	news.EvPlantDisrupt:   3,
	news.EvFundraise:      3,
	news.EvPolicy:         3,
	news.EvBusinessUpdate: 2, // guidance / business updates are rule-importance 2
}

// Candidate is one story × one company waiting to be screened.
type Candidate struct {
	Kind         string // news | filing
	ID           int64
	Title        string
	Body         string
	URL          string
	Source       string
	Ref          string // url_hash | EXCHANGE:ref (the holder alert's dedupe key is Kind+":"+Ref)
	EventType    string
	Importance   int
	PublishedAt  time.Time
	InstrumentID int64
	Symbol       string
	MCap         string // large | mid | small | micro | ""
	Nifty500     bool
	Listed       bool // stock, active
	Companies    int  // companies matched to the story (news); group stories are skipped
	HasImpact    bool // a news_impact row already exists for this story × company (no AI needed)
	PickedToday  bool // the company already has a pick today
	DupFiling    bool // BSE copy of an NSE filing
}

// Liquid: Nifty 500 or large/mid cap.
func (c Candidate) Liquid() bool { return c.Nifty500 || c.MCap == "large" || c.MCap == "mid" }

func liquidRank(c Candidate) int {
	switch {
	case c.MCap == "large":
		return 0
	case c.Nifty500 && c.MCap == "mid":
		return 1
	case c.Nifty500:
		return 2
	case c.MCap == "mid":
		return 3
	}
	return 4
}

// Eligible is the code pre-filter. The reason is stored as pick_state when false.
func Eligible(c Candidate, now time.Time, maxAge time.Duration) (bool, string) {
	min, ok := pickEvents[c.EventType]
	switch {
	case !c.Listed || c.Symbol == "":
		return false, "ineligible"
	case now.Sub(c.PublishedAt) > maxAge:
		return false, "ineligible"
	case !ok || c.Importance < min:
		return false, "ineligible"
	case !c.Liquid():
		return false, "ineligible"
	case c.Kind == "news" && c.Companies > 3: // "Tata group stocks fall" — not one company's story
		return false, "ineligible"
	case c.DupFiling || c.PickedToday:
		return false, "duplicate"
	}
	return true, ""
}

// Rank orders eligible candidates: stories with an impact already (free) first, then importance,
// liquidity, newest.
func Rank(cs []Candidate) {
	sort.SliceStable(cs, func(i, j int) bool {
		a, b := cs[i], cs[j]
		if a.HasImpact != b.HasImpact {
			return a.HasImpact
		}
		if a.Importance != b.Importance {
			return a.Importance > b.Importance
		}
		if liquidRank(a) != liquidRank(b) {
			return liquidRank(a) < liquidRank(b)
		}
		return a.PublishedAt.After(b.PublishedAt)
	})
}

// Material: an impact worth a pick (size medium/large, confidence medium/high, a clear direction).
func Material(a impact.Analysis) bool {
	return (a.Size == "medium" || a.Size == "large") && (a.Confidence == "medium" || a.Confidence == "high") &&
		a.Direction != "neutral"
}

// Suggestion is a code rule over the impact: negative → avoid; positive with high confidence → buy;
// everything else (positive medium confidence, mixed) → watch.
func Suggestion(a impact.Analysis) string {
	switch {
	case a.Direction == "negative":
		return "avoid"
	case a.Direction == "positive" && a.Confidence == "high":
		return "buy"
	}
	return "watch"
}

// ActionOf: a pick call → its What to do action (buy → CONSIDER BUYING, avoid → AVOID FOR NOW, else WAIT & WATCH).
func ActionOf(call string) string {
	switch strings.ToLower(call) {
	case "buy":
		return impact.ActConsiderBuy
	case "avoid":
		return impact.ActAvoidForNow
	}
	return impact.ActWaitWatch
}

// CallOf is the inverse of ActionOf.
func CallOf(action string) string {
	switch action {
	case impact.ActConsiderBuy:
		return "buy"
	case impact.ActAvoidForNow:
		return "avoid"
	}
	return "watch"
}

// PickAdvice decides the pick's call with the rule every news card uses (impact.Advise, for a user who
// neither holds nor starred the stock) and keeps the AI-only Suggestion as a ceiling: buy only when both
// say buy, avoid when Advise says avoid (negative news of size medium+ with a score ≥ 40), else watch.
func PickAdvice(a impact.Analysis, symbol string, snap impact.Snapshot) (string, impact.Advice) {
	in := impact.AdviceInputs{Symbol: symbol, Direction: a.Direction, Size: a.Size, AIConfidence: a.Confidence,
		Watch: a.WatchNext, Relation: impact.RelMarket, Stock: snap}
	if a.Score != nil {
		in.Score = a.Score.Value
	}
	adv := impact.Advise(in)
	call := CallOf(adv.Action)
	if call == "buy" && Suggestion(a) != "buy" {
		call = "watch"
		adv.Action = impact.ActWaitWatch
		facts, _, _ := strings.Cut(adv.Reason, " — ")
		adv.Reason = facts + " — the AI's own confidence is not high enough for a buy call; the stock itself looks attractive"
	}
	return call, adv
}

// Horizon maps the impact horizon to the pick horizon. "next_session" is "today" when the next session
// is today (pre-market news), else "tomorrow".
func Horizon(h string, s impact.Session, today time.Time) string {
	switch h {
	case "today":
		return "today"
	case "weeks", "long_term":
		return "weeks"
	}
	if !s.NextSession.IsZero() && s.NextSession.Format("2006-01-02") == today.Format("2006-01-02") {
		return "today"
	}
	return "tomorrow"
}

// Recipient is one user's state for a pick alert.
type Recipient struct {
	UserID        uuid.UUID
	Linked        bool
	OptedIn       bool // notification_channel.news_picks && enabled (no row = defaults = on)
	Watcher       bool // holds or starred the stock → gets the regular impact alert instead
	GotStoryAlert bool // already has an alert_event for this story (holder/starred impact alert)
	SentToday     int  // news_pick alerts queued today
}

// Recipients applies the opt-in, dedupe and per-user daily cap rules.
func Recipients(rs []Recipient, perUserDaily int) []uuid.UUID {
	var out []uuid.UUID
	for _, r := range rs {
		if !r.Linked || !r.OptedIn || r.Watcher || r.GotStoryAlert || r.SentToday >= perUserDaily {
			continue
		}
		out = append(out, r.UserID)
	}
	return out
}

// Plan actions.
const (
	ActReuse  = "reuse"  // an impact row exists: no AI cost
	ActAI     = "ai"     // analyse now
	ActCapped = "capped" // daily AI cap reached: the story is closed without a pick
	ActLater  = "later"  // per-run cap, or another story on the same stock this run: retry next tick
)

type Step struct {
	C   Candidate
	Act string
}

// PlanRun ranks eligible candidates and assigns actions under the caps: usedToday AI analyses were
// already spent today (cfg.DailyCap per IST day) and at most cfg.PerRun new ones run now. Only the best
// story per stock is tried in one run.
func PlanRun(eligible []Candidate, usedToday int, cfg Config) []Step {
	cs := append([]Candidate(nil), eligible...)
	Rank(cs)
	steps := make([]Step, 0, len(cs))
	seen := map[int64]bool{}
	calls := 0
	for _, c := range cs {
		act := ActAI
		switch {
		case seen[c.InstrumentID]:
			act = ActLater
		case c.HasImpact:
			act = ActReuse
		case usedToday+calls >= cfg.DailyCap:
			act = ActCapped
		case calls >= cfg.PerRun:
			act = ActLater
		default:
			calls++
		}
		if act != ActLater {
			seen[c.InstrumentID] = true
		}
		steps = append(steps, Step{c, act})
	}
	return steps
}
