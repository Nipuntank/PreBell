package alerts

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/impact"
	"prebell/api/internal/telegram"
)

// Enricher adjusts a due event's payload just before it is formatted (the stored row is not changed).
type Enricher func(ctx context.Context, userID uuid.UUID, kind string, impactID, instrumentID *int64, payload []byte) []byte

// Chain runs enrichers in order (each sees the previous one's payload).
func Chain(es ...Enricher) Enricher {
	return func(ctx context.Context, userID uuid.UUID, kind string, impactID, instrumentID *int64, payload []byte) []byte {
		for _, e := range es {
			if e != nil {
				payload = e(ctx, userID, kind, impactID, instrumentID, payload)
			}
		}
		return payload
	}
}

// ScoreEnricher adds the confidence-score line (impact.ConfidenceScore) to news_impact / filing and
// signal_change payloads that have none — rows queued before scores existed, and Python-produced
// signal alerts — so every such Telegram message carries a score. Any error leaves the payload as is.
func ScoreEnricher(pool *pgxpool.Pool) Enricher {
	return func(ctx context.Context, _ uuid.UUID, kind string, impactID, instrumentID *int64, payload []byte) []byte {
		var p telegram.Payload
		if err := json.Unmarshal(payload, &p); err != nil || strings.TrimSpace(p.HTML) != "" {
			return payload
		}
		for _, l := range p.Lines {
			if _, _, ok := telegram.ParseConfidence(l); ok {
				return payload
			}
		}
		var sc *impact.Score
		var err error
		switch {
		case (kind == "news_impact" || kind == "filing") && impactID != nil:
			sc, err = impact.ImpactScore(ctx, pool, *impactID, impact.ScoreImpact)
		case kind == "signal_change" && instrumentID != nil:
			sc, err = impact.SignalScore(ctx, pool, *instrumentID)
		default:
			return payload
		}
		if err != nil || sc == nil {
			if err != nil {
				slog.Warn("alert confidence score failed", "kind", kind, "err", err)
			}
			return payload
		}
		p.Lines = InsertScoreLine(p.Lines, sc.Line())
		b, err := json.Marshal(p)
		if err != nil {
			return payload
		}
		return b
	}
}

// InsertScoreLine puts the score line right after the "Impact: …" line, or at the end.
func InsertScoreLine(lines []string, line string) []string {
	out := make([]string, 0, len(lines)+1)
	done := false
	for _, l := range lines {
		out = append(out, l)
		if !done && strings.HasPrefix(strings.TrimSpace(l), "Impact: ") {
			out, done = append(out, line), true
		}
	}
	if !done {
		out = append(out, line)
	}
	return out
}

// AdviceEnricher adds the recipient's What to do / Stock check / Good time to buy lines (impact.Advise)
// to news_impact / filing payloads queued without them (rows queued before advice existed). It runs
// after ScoreEnricher so the advice uses the same confidence score the card shows. The user must still
// hold or star the stock; any error leaves the payload as is.
func AdviceEnricher(pool *pgxpool.Pool, loc *time.Location) Enricher {
	return func(ctx context.Context, userID uuid.UUID, kind string, _, instrumentID *int64, payload []byte) []byte {
		if (kind != "news_impact" && kind != "filing") || instrumentID == nil {
			return payload
		}
		var p telegram.Payload
		if err := json.Unmarshal(payload, &p); err != nil || strings.TrimSpace(p.HTML) != "" || len(p.Lines) == 0 {
			return payload
		}
		for _, l := range p.Lines {
			if _, _, ok := telegram.ParseWhatToDo(l); ok {
				return payload
			}
		}
		rel, err := impact.Relation(ctx, pool, userID, *instrumentID)
		if err != nil || rel == "" {
			if err != nil {
				slog.Warn("alert advice relation failed", "err", err)
			}
			return payload
		}
		c := telegram.NewsCardFromLines(kind, p.Title, p.Lines, p.URL)
		in := impact.AdviceInputs{Symbol: c.Symbol, Direction: c.Direction, Size: sizeKey(c.Size), AIConfidence: c.Confidence,
			Score: c.Score, Watch: c.Watch, Relation: rel}
		adv, err := impact.AdviseUser(ctx, pool, loc, userID, *instrumentID, in, nil)
		if err != nil {
			slog.Warn("alert advice failed", "err", err)
			return payload
		}
		p.Lines = impact.InsertAdvice(p.Lines, adv.Lines())
		b, err := json.Marshal(p)
		if err != nil {
			return payload
		}
		return b
	}
}

// sizeKey: "small (<1%)" → "small".
func sizeKey(label string) string {
	k, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(label)), " ")
	return k
}
