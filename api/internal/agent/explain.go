package agent

// AI explanation (3 lines) per signal — fast tier (Haiku 5.5 / Gemini Flash-Lite), only for instruments
// someone stars or holds, only for the latest non-backfill signal date. Signals themselves are computed
// in code (Python job). On Gemini's free tier the run is capped by llm.DailyCallsLeft("signal_explain");
// when the cap or Google's daily quota is hit it stops and returns llm.ErrDailyCap / ErrQuotaExhausted
// with the rows done so far (the job records "skipped", the rest is explained on the next run/day).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"prebell/api/internal/llm"
)

const explainSystem = `You explain a stock signal produced by transparent code rules for an Indian retail investor.
Write exactly 3 short lines (max ~25 words each), plain text, no bullets or markdown:
1) what the signal is and the main reason, 2) the supporting or conflicting factor, 3) the main risk or what would change the signal.
Use only the numbers in the JSON you are given and keep their dates. Do not add facts. Do not give price targets beyond the buy zone given.`

// ExplainSignals fills signal_daily.explanation for the newest signal date. Returns rows explained.
func (a *Agent) ExplainSignals(ctx context.Context, limit int) (int, error) {
	if !a.Configured() {
		return 0, llm.ErrNotConfigured
	}
	if limit <= 0 {
		limit = 200
	}
	capHit := false
	if left, capped := a.LLM.DailyCallsLeft(ctx, "signal_explain"); capped {
		if left == 0 {
			return 0, llm.ErrDailyCap
		}
		if left < limit {
			limit, capHit = left, true
		}
	}
	rows, err := a.DB.Query(ctx, `
	  select s.instrument_id, s.signal_date, coalesce(i.nse_symbol, i.name), i.name, i.sector, s.signal, s.prev_signal,
	         s.buy_zone_low::float8, s.buy_zone_high::float8, s.price::float8, s.reasons
	  from signal_daily s join instrument i on i.id = s.instrument_id
	  where s.signal_date = (select max(signal_date) from signal_daily where not is_backfill)
	    and not s.is_backfill and s.explanation is null
	    and s.instrument_id in (select instrument_id from star where instrument_id is not null
	                            union select instrument_id from holding where qty > 0 and instrument_id is not null)
	  order by s.instrument_id limit $1`, limit)
	if err != nil {
		return 0, err
	}
	type job struct {
		id   int64
		date time.Time
		in   map[string]any
	}
	var jobs []job
	for rows.Next() {
		var j job
		var sym, name, sig string
		var sector, prev *string
		var lo, hi, price *float64
		var reasons []byte
		if err := rows.Scan(&j.id, &j.date, &sym, &name, &sector, &sig, &prev, &lo, &hi, &price, &reasons); err != nil {
			rows.Close()
			return 0, err
		}
		var r any
		_ = json.Unmarshal(reasons, &r)
		j.in = map[string]any{"symbol": sym, "name": name, "sector": sector, "date": dstr(j.date), "signal": SignalLabel(sig),
			"previous_signal": prev, "buy_zone": map[string]any{"low": rp(lo), "high": rp(hi)}, "close": rp(price), "reasons": r}
		jobs = append(jobs, j)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, j := range jobs {
		b, _ := json.Marshal(j.in)
		res, err := a.LLM.Do(ctx, llm.Call{Purpose: "signal_explain", Model: llm.ModelFast, System: explainSystem,
			User: string(b), MaxTokens: 400, Effort: "low"})
		if errors.Is(err, llm.ErrDailyCap) || errors.Is(err, llm.ErrQuotaExhausted) || errors.Is(err, llm.ErrRateLimited) {
			return n, err // free-tier limit: stop, keep what is done
		}
		if err != nil {
			return n, fmt.Errorf("explain %d: %w", j.id, err)
		}
		text := strings.TrimSpace(res.Text)
		if text == "" {
			continue
		}
		if _, err := a.DB.Exec(ctx, `update signal_daily set explanation = $3, explained_at = now() where instrument_id = $1 and signal_date = $2`,
			j.id, j.date, text); err != nil {
			return n, err
		}
		n++
	}
	if capHit && len(jobs) == limit {
		return n, llm.ErrDailyCap // more rows may be waiting for tomorrow's budget
	}
	return n, nil
}
