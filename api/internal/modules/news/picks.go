package news

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"prebell/api/internal/httpx"
	"prebell/api/internal/news"
	"prebell/api/internal/newspicks"
	"prebell/api/internal/premarket"
)

type pickView struct {
	ID           int64      `json:"id"`
	PickDate     string     `json:"pickDate"`
	Symbol       string     `json:"symbol"`
	Name         string     `json:"name"`
	Title        string     `json:"title"`
	EventType    *string    `json:"eventType"`
	EventLabel   string     `json:"eventLabel"`
	Direction    string     `json:"direction"`
	Size         string     `json:"size"`
	Confidence   string     `json:"confidence"`
	Score        *int       `json:"score,omitempty"`    // PreBell confidence score 0–100 (news_impact.context.pick_score)
	ScoreWhy     *string    `json:"scoreWhy,omitempty"` // its top drivers
	Suggestion   string     `json:"suggestion"`
	Horizon      string     `json:"horizon"`
	Why          string     `json:"why"`
	PriceAtPick  *float64   `json:"priceAtPick"`
	PriceSource  *string    `json:"priceSource"`
	PublishedAt  *time.Time `json:"publishedAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	ImpactID     *int64     `json:"impactId"`
	NewsID       *int64     `json:"newsId"`
	FilingID     *int64     `json:"filingId"`
	URL          *string    `json:"url"`
	CurrentPrice *float64   `json:"currentPrice"`
	ChangePct    *float64   `json:"changePct"`  // since the pick
	Favourable   *bool      `json:"favourable"` // move agrees with the call (positive ↔ up, negative ↔ down); nil for mixed / no price yet
	CheckExcess  *float64   `json:"checkExcessReturnPct"`
	CheckCorrect *bool      `json:"checkDirectionCorrect"` // impact_check (next session vs NIFTY 50)
	Summary      *string    `json:"summary"`               // gist for the card: AI impact summary → feed text → filing body
}

type trackRow struct {
	Key        string   `json:"key"`
	Picks      int      `json:"picks"`
	Checked    int      `json:"checked"`
	Correct    int      `json:"correct"`
	AccuracyPc *float64 `json:"accuracyPct"`
	AvgExcess  *float64 `json:"avgExcessReturnPct"`
}

// pickTrack: news picks scored by the impact_check job (direction vs next-session move net of NIFTY 50),
// overall and by suggestion. Shared with the impact scorecard.
func (s *handlers) pickTrack(ctx context.Context, days int) ([]trackRow, error) {
	rows, err := s.Pool.Query(ctx, `select coalesce(p.suggestion, 'all'), count(*)::int,
			count(c.impact_id) filter (where c.direction_correct is not null)::int,
			count(*) filter (where c.direction_correct)::int,
			round(avg(c.excess_return * 100), 2)::float8
		from news_pick p left join impact_check c on c.impact_id = p.impact_id
		where p.pick_date >= current_date - $1::int
		group by rollup (p.suggestion) order by 1`, days)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (trackRow, error) {
		var x trackRow
		err := r.Scan(&x.Key, &x.Picks, &x.Checked, &x.Correct, &x.AvgExcess)
		if x.Checked > 0 {
			v := float64(int(float64(x.Correct)/float64(x.Checked)*1000+0.5)) / 10
			x.AccuracyPc = &v
		}
		return x, err
	})
}

func (s *handlers) newsPicks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days <= 0 || days > 90 {
		days = 7
	}
	rows, err := s.Pool.Query(ctx, `
		select p.id, p.pick_date, coalesce(i.nse_symbol, i.bse_code, ''), i.name, p.title, p.event_type, p.direction, p.size,
		       p.confidence, p.suggestion, p.horizon, p.why, p.price_at_pick::float8, p.price_source, p.published_at, p.created_at,
		       p.impact_id, p.news_id, p.filing_id, coalesce(n.url, f.url),
		       case when q.quoted_at > p.created_at then q.ltp else st.close end::float8,
		       (c.excess_return * 100)::float8, c.direction_correct,
		       coalesce(nullif(ni.summary, ''), nullif(n.description, ''), nullif(f.body, '')),
		       (ni.context -> 'pick_score' ->> 'value')::int, ni.context -> 'pick_score' ->> 'why'
		from news_pick p join instrument i on i.id = p.instrument_id
		left join news_impact ni on ni.id = p.impact_id
		left join news_item n on n.id = p.news_id
		left join filing f on f.id = p.filing_id
		left join quote_latest q on q.instrument_id = p.instrument_id
		left join instrument_stat st on st.instrument_id = p.instrument_id
		left join impact_check c on c.impact_id = p.impact_id
		where p.pick_date >= current_date - $1::int
		order by p.pick_date desc, p.created_at desc limit 200`, days)
	if err != nil {
		failPicks(w, err)
		return
	}
	picks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pickView, error) {
		var x pickView
		var d time.Time
		err := row.Scan(&x.ID, &d, &x.Symbol, &x.Name, &x.Title, &x.EventType, &x.Direction, &x.Size, &x.Confidence, &x.Suggestion,
			&x.Horizon, &x.Why, &x.PriceAtPick, &x.PriceSource, &x.PublishedAt, &x.CreatedAt, &x.ImpactID, &x.NewsID, &x.FilingID,
			&x.URL, &x.CurrentPrice, &x.CheckExcess, &x.CheckCorrect, &x.Summary, &x.Score, &x.ScoreWhy)
		x.Summary = Clip(x.Summary)
		x.PickDate = d.Format("2006-01-02")
		if x.EventType != nil {
			x.EventLabel = news.Events[*x.EventType].Label
		}
		x.ChangePct, x.Favourable = outcome(x.Direction, x.PriceAtPick, x.CurrentPrice)
		return x, err
	})
	if err != nil {
		failPicks(w, err)
		return
	}
	track, err := s.pickTrack(ctx, 90)
	if err != nil {
		failPicks(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"days": days, "aiConfigured": picksAIConfigured(),
		"dailyCap": newspicks.ConfigFromEnv().DailyCap, "perUserDaily": newspicks.DefaultConfig().PerUserDaily,
		"picks": picks, "trackRecord": track, "disclaimer": newspicks.Disclaimer})
}

// outcome: % change since the pick and whether it agrees with the call's direction.
func outcome(direction string, at, now *float64) (*float64, *bool) {
	if at == nil || now == nil || *at <= 0 {
		return nil, nil
	}
	ch := math.Round((*now / *at - 1)*10000) / 100
	var fav *bool
	switch direction {
	case "positive":
		b := ch > 0
		fav = &b
	case "negative":
		b := ch < 0
		fav = &b
	}
	if ch == 0 {
		fav = nil
	}
	return &ch, fav
}

func failPicks(w http.ResponseWriter, err error) {
	slog.Error("phase7 api", "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "db error")
}

// picksAIConfigured is swappable in tests.
var picksAIConfigured = premarket.AIConfigured
