package impact

// Confidence score (0–100) shown on every Telegram message that says news will move a stock or
// suggests one (news impact, news pick, pre-market stock ideas, signal changes). It is computed by
// code from stored data — the AI's own low/medium/high word is only the starting point
// (docs/telegram.md §8, "Confidence score"):
//
//	base          AI confidence low 35 · medium 55 · high 75 (none: 50)
//	source        exchange filing +10 · major outlet +4 · news aggregator −4 · web search −6
//	corroboration +4 per other distinct source on the same story (±24 h), max +12
//	contradiction −8 per other analysis of the stock (±24 h) with the opposite direction, max −16
//	signal        PreBell's rule-based signal agrees +8 / disagrees −8 (wait counts half: ±4)
//	score         picks, ideas, signals: PreBell score_daily total vs 50 in the call's direction, ±6 (signals ±12)
//	track record  hit-rate of past calls (impact_check by event type; signal_outcome for signals), only with
//	              ≥ 10 samples, shrunk toward 50% with 10 pseudo-hits / 20 samples: (shrunk − 0.5) × 60, max ±12
//
// Neutral / mixed calls take no direction-based points (signal, score). The result is clamped to 5–95.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Score kinds.
const (
	ScoreImpact = "impact" // a news / filing impact on a held or starred stock
	ScorePick   = "pick"   // a market-wide news pick (buy / watch / avoid)
	ScoreIdea   = "idea"   // a pre-market "stock to watch"
	ScoreSignal = "signal" // a rule-based signal change
)

// Source classes.
const (
	SourceExchange   = "exchange"   // NSE / BSE filing
	SourceMajor      = "major"      // a major financial outlet
	SourceAggregator = "aggregator" // Google News item from a minor publisher
	SourceWeb        = "web"        // web search result
)

// ScoreInputs are the facts the score is built from (LoadScoreInputs reads them from the database).
type ScoreInputs struct {
	Kind          string
	AIConfidence  string   // low / medium / high ("" for ideas / signals)
	Direction     string   // positive / negative / neutral / mixed
	Source        string   // Source* class ("" = unknown, no points)
	SourceLabel   string   // "NSE filing", "Moneycontrol" (for the why line)
	Corroborating int      // other distinct sources on the same story
	Contradicting int      // other analyses of the stock with the opposite direction
	Signal        string   // PreBell signal for the stock: buy / accumulate / hold / wait / avoid ("" = none)
	ScoreTotal    *float64 // PreBell score_daily total 0–100 (nil = none)
	HitN          int      // past calls with a known outcome
	HitCorrect    int      // of which correct
	HitLabel      string   // "order win calls", "Buy signals"
}

// Part is one contribution to the score.
type Part struct {
	Label  string `json:"label"`
	Points int    `json:"points"`
}

// Score is the result: Value 5–95, Parts (base first), Why = base + the top 3 drivers.
type Score struct {
	Value int    `json:"value"`
	Why   string `json:"why"`
	Parts []Part `json:"parts"`
}

func dirSign(direction string) float64 {
	switch strings.ToLower(direction) {
	case "positive":
		return 1
	case "negative":
		return -1
	}
	return 0
}

// signalStance: buy / accumulate +1, avoid −1, wait −½, hold 0.
func signalStance(s string) float64 {
	switch strings.ToLower(s) {
	case "buy", "accumulate":
		return 1
	case "avoid":
		return -1
	case "wait":
		return -0.5
	}
	return 0
}

// SignalDirection: the direction a signal implies (buy → positive, avoid / wait → negative, hold → neutral).
func SignalDirection(s string) string {
	switch st := signalStance(s); {
	case st > 0:
		return "positive"
	case st < 0:
		return "negative"
	}
	return "neutral"
}

// CallDirection: a buy / watch / avoid call → positive / neutral / negative.
func CallDirection(call string) string {
	switch strings.ToLower(call) {
	case "buy":
		return "positive"
	case "avoid":
		return "negative"
	}
	return "neutral"
}

func clampInt(v, lo, hi int) int { return max(lo, min(hi, v)) }

func round(f float64) int { return int(math.Round(f)) }

// ConfidenceScore computes the score (see the package comment above for the formula).
func ConfidenceScore(in ScoreInputs) Score {
	var parts []Part
	add := func(label string, pts int) {
		if pts != 0 {
			parts = append(parts, Part{label, pts})
		}
	}
	base, baseLabel := 50, "no AI rating"
	switch strings.ToLower(in.AIConfidence) {
	case "low":
		base, baseLabel = 35, "AI: low"
	case "medium":
		base, baseLabel = 55, "AI: medium"
	case "high":
		base, baseLabel = 75, "AI: high"
	}
	if in.Kind == ScoreSignal {
		baseLabel = "rule-based signal"
	}
	src := in.SourceLabel
	switch in.Source {
	case SourceExchange:
		add(orStr(src, "exchange filing"), 10)
	case SourceMajor:
		add(orStr(src, "major outlet"), 4)
	case SourceAggregator:
		add(orStr(src, "news aggregator")+" (minor outlet)", -4)
	case SourceWeb:
		add("web search result", -6)
	}
	if n := in.Corroborating; n > 0 {
		add(fmt.Sprintf("%d more %s", n, plural(n, "source", "sources")), min(4*n, 12))
	}
	if n := in.Contradicting; n > 0 {
		add(fmt.Sprintf("%d opposite %s", n, plural(n, "call", "calls")), -min(8*n, 16))
	}
	dir := dirSign(in.Direction)
	if in.Kind != ScoreSignal && in.Signal != "" && dir != 0 {
		if pts := round(8 * signalStance(in.Signal) * dir); pts != 0 {
			verb := "agrees"
			if pts < 0 {
				verb = "disagrees"
			}
			add("signal "+capWord(in.Signal)+" "+verb, pts)
		}
	}
	if in.ScoreTotal != nil && dir != 0 && in.Kind != ScoreImpact {
		lim := 6.0
		if in.Kind == ScoreSignal {
			lim = 12
		}
		pts := round(math.Max(-lim, math.Min(lim, (*in.ScoreTotal-50)/5*dir*lim/6)))
		add(fmt.Sprintf("PreBell score %.0f/100", *in.ScoreTotal), pts)
	}
	if in.HitN >= 10 {
		shrunk := (float64(in.HitCorrect) + 10) / (float64(in.HitN) + 20)
		pts := clampInt(round((shrunk-0.5)*60), -12, 12)
		add(fmt.Sprintf("%s right %.0f%% (n=%d)", orStr(in.HitLabel, "past calls"), 100*float64(in.HitCorrect)/float64(in.HitN), in.HitN), pts)
	}

	total := base
	for _, p := range parts {
		total += p.Points
	}
	s := Score{Value: clampInt(total, 5, 95), Parts: append([]Part{{baseLabel, base}}, parts...)}
	top := append([]Part(nil), parts...)
	sort.SliceStable(top, func(i, j int) bool { return abs(top[i].Points) > abs(top[j].Points) })
	why := []string{baseLabel}
	for i, p := range top {
		if i == 3 {
			break
		}
		why = append(why, p.Label+" "+signedPts(p.Points))
	}
	s.Why = strings.Join(why, " · ")
	return s
}

// signedPts: "+8" / "−4" (a real minus, like every other number in PreBell messages).
func signedPts(v int) string {
	if v < 0 {
		return fmt.Sprintf("−%d", -v)
	}
	return fmt.Sprintf("+%d", v)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func orStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func capWord(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Line is the plain payload line the Telegram formatter turns into "🎯 Confidence 72/100 ●●●●○":
// "Confidence: 72/100 — AI: medium · NSE filing +10 · signal Buy agrees +8".
func (s Score) Line() string { return fmt.Sprintf("Confidence: %d/100 — %s", s.Value, s.Why) }

// ---------- source classes ----------

// majorOutlets are matched on a normalised publisher name (publisherKey).
var majorOutlets = map[string]bool{
	"moneycontrol": true, "et_markets": true, "bs": true, "mint": true, "livemint": true,
	"the economic times": true, "economic times": true, "economictimes": true, "et now": true, "etmarkets": true,
	"business standard": true, "business-standard": true, "cnbc tv18": true, "cnbctv18": true, "cnbc-tv18": true,
	"businessline": true, "the hindu businessline": true, "thehindubusinessline": true, "reuters": true, "bloomberg": true,
	"financial express": true, "the financial express": true, "financialexpress": true, "ndtv profit": true, "ndtvprofit": true,
	"business today": true, "businesstoday": true, "zee business": true, "marketwatch": true, "the hindu": true,
}

var outletLabels = map[string]string{"moneycontrol": "Moneycontrol", "et_markets": "ET Markets", "bs": "Business Standard", "mint": "Mint"}

// publisherLabel: "https://www.fintechbiznews.com/" → "fintechbiznews.com", "Moneycontrol.com" stays.
func publisherLabel(p string) string {
	p = strings.TrimSpace(p)
	for _, pre := range []string{"https://", "http://", "www."} {
		p = strings.TrimPrefix(p, pre)
	}
	return strings.TrimRight(p, "/")
}

// publisherKey: lower-case label without a .com / .in / .co.in suffix ("Moneycontrol.com" → "moneycontrol").
func publisherKey(p string) string {
	k := strings.ToLower(publisherLabel(p))
	for _, suf := range []string{".co.in", ".com", ".in", ".net"} {
		k = strings.TrimSuffix(k, suf)
	}
	return k
}

// SourceClass: item kind + source key (+ the publisher behind a Google News link) → class and label.
func SourceClass(itemKind, source, publisher string) (class, label string) {
	src := strings.ToLower(strings.TrimSpace(source))
	pub := publisherLabel(publisher)
	switch {
	case itemKind == "filing" || src == "nse" || src == "bse":
		return SourceExchange, strings.ToUpper(src) + " filing"
	case src == "web_search":
		return SourceWeb, "web search"
	case majorOutlets[src]:
		return SourceMajor, outletLabels[src]
	case src == "google_news" && majorOutlets[publisherKey(pub)]:
		return SourceMajor, pub
	case src == "google_news":
		return SourceAggregator, orStr(pub, "Google News")
	}
	return "", ""
}

// ---------- loading the inputs ----------

// ScoreRef identifies what to score.
type ScoreRef struct {
	Kind         string // Score* kind
	ItemKind     string // news / filing ("" for signals and ideas without a story)
	ItemID       int64
	ImpactID     int64 // the analysis itself (excluded from contradictions)
	InstrumentID int64
	Direction    string // positive / negative / neutral / mixed; for ScoreSignal the signal itself (buy …)
	AIConfidence string
	EventType    string
	PublishedAt  time.Time
}

// LoadScoreInputs reads the score's inputs: source class, corroborating sources (other news on the same
// stock within ±24 h with a similar headline or the same event type, plus exchange filings of that
// event type), contradicting analyses, the latest live signal and score, and the track record.
func LoadScoreInputs(ctx context.Context, pool *pgxpool.Pool, r ScoreRef) (ScoreInputs, error) {
	in := ScoreInputs{Kind: r.Kind, AIConfidence: r.AIConfidence, Direction: r.Direction}
	at := r.PublishedAt
	if at.IsZero() {
		at = time.Now()
	}
	ev := r.EventType
	if ev == "" {
		ev = "other"
	}
	switch r.ItemKind {
	case "news":
		var src, pub, title string
		if err := pool.QueryRow(ctx, `select source, coalesce(publisher, ''), title from news_item where id = $1`, r.ItemID).Scan(&src, &pub, &title); err != nil {
			return in, err
		}
		in.Source, in.SourceLabel = SourceClass("news", src, pub)
		own := strings.ToLower(orStr(pub, src))
		if err := pool.QueryRow(ctx, `
			select count(distinct s) from (
			  select lower(coalesce(nullif(n.publisher, ''), n.source)) as s
			  from news_item n join news_company nc on nc.news_id = n.id and nc.instrument_id = $1
			  where n.id <> $2 and n.published_at between $3::timestamptz - interval '24 hours' and $3::timestamptz + interval '24 hours'
			    and (similarity(n.title, $4) > 0.3 or ($5 <> 'other' and n.event_type = $5))
			  union all
			  select 'exchange' from filing f
			  where f.instrument_id = $1 and $5 <> 'other' and f.event_type = $5
			    and f.published_at between $3::timestamptz - interval '24 hours' and $3::timestamptz + interval '24 hours'
			) x where s <> $6`, r.InstrumentID, r.ItemID, at, title, ev, own).Scan(&in.Corroborating); err != nil {
			return in, err
		}
	case "filing":
		var exch string
		if err := pool.QueryRow(ctx, `select exchange from filing where id = $1`, r.ItemID).Scan(&exch); err != nil {
			return in, err
		}
		in.Source, in.SourceLabel = SourceClass("filing", exch, "")
		if err := pool.QueryRow(ctx, `
			select count(distinct lower(coalesce(nullif(n.publisher, ''), n.source)))
			from news_item n join news_company nc on nc.news_id = n.id and nc.instrument_id = $1
			where $3 <> 'other' and n.event_type = $3
			  and n.published_at between $2::timestamptz - interval '24 hours' and $2::timestamptz + interval '24 hours'`,
			r.InstrumentID, at, ev).Scan(&in.Corroborating); err != nil {
			return in, err
		}
	}
	if d := dirSign(r.Direction); d != 0 {
		opp := "negative"
		if d < 0 {
			opp = "positive"
		}
		if err := pool.QueryRow(ctx, `select count(*) from news_impact where instrument_id = $1 and id <> $2 and direction = $3
			and coalesce(published_at, created_at) between $4::timestamptz - interval '24 hours' and $4::timestamptz + interval '24 hours'`,
			r.InstrumentID, r.ImpactID, opp, at).Scan(&in.Contradicting); err != nil {
			return in, err
		}
	}
	var sig *string
	_ = pool.QueryRow(ctx, `select signal from signal_daily where instrument_id = $1 and not is_backfill and signal_date <= $2::date
		order by signal_date desc limit 1`, r.InstrumentID, at).Scan(&sig)
	if sig != nil {
		in.Signal = *sig
	}
	var tot *float64
	_ = pool.QueryRow(ctx, `select total::float8 from score_daily where instrument_id = $1 and score_date <= $2::date and total is not null
		order by score_date desc limit 1`, r.InstrumentID, at).Scan(&tot)
	in.ScoreTotal = tot

	if r.Kind == ScoreSignal {
		in.Signal = ""
		var correct string
		switch signalStance(r.Direction) {
		case 1:
			correct = "o.ret_3m > o.bench_3m"
		case -1, -0.5:
			correct = "o.ret_3m < o.bench_3m"
		}
		if correct != "" {
			_ = pool.QueryRow(ctx, `select count(*), count(*) filter (where `+correct+`) from signal_outcome o
				where o.signal = $1 and o.ret_3m is not null and o.bench_3m is not null`, strings.ToLower(r.Direction)).Scan(&in.HitN, &in.HitCorrect)
			in.HitLabel = capWord(r.Direction) + " signals (3m)"
		}
		in.Direction = SignalDirection(r.Direction)
		return in, nil
	}
	if err := pool.QueryRow(ctx, `select count(*), count(*) filter (where c.direction_correct)
		from impact_check c join news_impact ni on ni.id = c.impact_id
		where c.direction_correct is not null and coalesce(ni.event_type, 'other') = $1`, ev).Scan(&in.HitN, &in.HitCorrect); err != nil {
		return in, err
	}
	in.HitLabel = strings.ReplaceAll(ev, "_", " ") + " calls"
	return in, nil
}

// StoredScore reads news_impact.context[key] ("score" for the impact, "pick_score" for a pick).
func StoredScore(ctx context.Context, pool *pgxpool.Pool, impactID int64, key string) (*Score, error) {
	var raw []byte
	if err := pool.QueryRow(ctx, `select context -> $2 from news_impact where id = $1`, impactID, key).Scan(&raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var s Score
	if err := json.Unmarshal(raw, &s); err != nil || s.Value == 0 {
		return nil, err
	}
	return &s, nil
}

// SaveScore writes news_impact.context[key] (the impact row is shared by every user).
func SaveScore(ctx context.Context, pool *pgxpool.Pool, impactID int64, key string, s Score) error {
	b, _ := json.Marshal(s)
	_, err := pool.Exec(ctx, `update news_impact set context = coalesce(context, '{}'::jsonb) || jsonb_build_object($2::text, $3::jsonb) where id = $1`,
		impactID, key, b)
	return err
}

// ImpactScore returns the stored score of an analysis (kind ScoreImpact, key "score") or of the news
// pick built on it (kind ScorePick, key "pick_score"), computing and saving it on first use.
func ImpactScore(ctx context.Context, pool *pgxpool.Pool, impactID int64, kind string) (*Score, error) {
	key := "score"
	if kind == ScorePick {
		key = "pick_score"
	} else {
		kind = ScoreImpact
	}
	if s, err := StoredScore(ctx, pool, impactID, key); err != nil || s != nil {
		return s, err
	}
	r := ScoreRef{Kind: kind, ImpactID: impactID}
	var newsID, filingID *int64
	var ev *string
	var pub *time.Time
	if err := pool.QueryRow(ctx, `select news_id, filing_id, instrument_id, direction, confidence, event_type, coalesce(published_at, created_at)
		from news_impact where id = $1`, impactID).Scan(&newsID, &filingID, &r.InstrumentID, &r.Direction, &r.AIConfidence, &ev, &pub); err != nil {
		return nil, err
	}
	switch {
	case newsID != nil:
		r.ItemKind, r.ItemID = "news", *newsID
	case filingID != nil:
		r.ItemKind, r.ItemID = "filing", *filingID
	}
	if ev != nil {
		r.EventType = *ev
	}
	if pub != nil {
		r.PublishedAt = *pub
	}
	in, err := LoadScoreInputs(ctx, pool, r)
	if err != nil {
		return nil, err
	}
	s := ConfidenceScore(in)
	return &s, SaveScore(ctx, pool, impactID, key, s)
}

// SignalScore scores the latest live signal of a stock (signal_change alerts). Not stored: it is cheap
// and the signal row has no JSON field for it.
func SignalScore(ctx context.Context, pool *pgxpool.Pool, instrumentID int64) (*Score, error) {
	var sig string
	var at time.Time
	if err := pool.QueryRow(ctx, `select signal, signal_date from signal_daily where instrument_id = $1 and not is_backfill
		order by signal_date desc limit 1`, instrumentID).Scan(&sig, &at); err != nil {
		return nil, err
	}
	in, err := LoadScoreInputs(ctx, pool, ScoreRef{Kind: ScoreSignal, InstrumentID: instrumentID, Direction: sig, PublishedAt: at})
	if err != nil {
		return nil, err
	}
	s := ConfidenceScore(in)
	return &s, nil
}
