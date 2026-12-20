package llm

// Free-tier safety for Gemini (Google AI Studio free tier). Three layers, all per process:
//
//  1. rate limiter — at most GEMINI_RPM requests per model in any 60 s window (default 8; the free tier
//     allows roughly 10–15 RPM per Flash-class model and the exact numbers are only shown on
//     aistudio.google.com/rate-limit, so we stay below them). Callers wait for a slot.
//  2. daily caps for bulk jobs — news impact (+ headline matching) and signal explanations stop after
//     GEMINI_DAILY_CAP_NEWS / GEMINI_DAILY_CAP_SIGNAL_EXPLAIN calls per IST day (counted from ai_usage),
//     so they cannot eat the free daily quota that chat needs. Chat and reports are not capped here.
//  3. quota exhausted — when Google answers 429 for a per-day quota, the model is parked until the next
//     midnight Pacific (when Google resets RPD) and calls fail fast with ErrQuotaExhausted.
//
// Claude calls are unaffected by all three.

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	DefaultGeminiRPM             = 8
	DefaultDailyCapNews          = 100 // impact + news_match calls per IST day
	DefaultDailyCapSignalExplain = 50
)

var (
	// ErrRateLimited: the provider kept answering 429 (requests per minute) after our retries.
	ErrRateLimited = errors.New("AI rate limit reached (free tier) — try again in a minute")
	// ErrQuotaExhausted: the provider's daily free quota is used up for this model.
	ErrQuotaExhausted = errors.New("AI daily free quota used up — it resets at midnight Pacific time")
	// ErrDailyCap: our own per-job daily cap (Gemini free tier) is reached; bulk jobs skip.
	ErrDailyCap = errors.New("daily AI cap for this job reached (Gemini free tier)")
)

// capGroup maps a usage purpose to its daily-capped group ("" = not capped).
func capGroup(purpose string) string {
	switch purpose {
	case "impact", "news_match":
		return "news"
	case "signal_explain":
		return "signal_explain"
	}
	return ""
}

func groupPurposes(group string) []string {
	switch group {
	case "news":
		return []string{"impact", "news_match"}
	case "signal_explain":
		return []string{"signal_explain"}
	}
	return nil
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil && v >= 0 {
		return v
	}
	return def
}

// DailyCap returns the daily call cap for a purpose under Gemini (0, false = not capped).
func DailyCap(purpose string) (int, bool) {
	switch capGroup(purpose) {
	case "news":
		return envInt("GEMINI_DAILY_CAP_NEWS", DefaultDailyCapNews), true
	case "signal_explain":
		return envInt("GEMINI_DAILY_CAP_SIGNAL_EXPLAIN", DefaultDailyCapSignalExplain), true
	}
	return 0, false
}

// ---- 1. rate limiter (sliding 60 s window per model) ----

type rateLimiter struct {
	mu   sync.Mutex
	rpm  int
	hits map[string][]time.Time
	now  func() time.Time
}

var geminiLimiter = &rateLimiter{hits: map[string][]time.Time{}, now: time.Now}

func (l *rateLimiter) limit() int {
	if l.rpm > 0 {
		return l.rpm
	}
	if n := envInt("GEMINI_RPM", DefaultGeminiRPM); n > 0 {
		return n
	}
	return DefaultGeminiRPM
}

// Wait blocks until a request to model may be sent (or ctx ends). maxWait > 0 bounds the wait
// (bulk jobs: better to skip an item than to stall a cron job); beyond it Wait returns ErrRateLimited.
func (l *rateLimiter) Wait(ctx context.Context, model string, maxWait time.Duration) error {
	var deadline time.Time
	if maxWait > 0 {
		deadline = l.now().Add(maxWait)
	}
	for {
		l.mu.Lock()
		now := l.now()
		w := l.hits[model]
		i := 0
		for i < len(w) && now.Sub(w[i]) >= time.Minute {
			i++
		}
		w = w[i:]
		if len(w) < l.limit() {
			l.hits[model] = append(w, now)
			l.mu.Unlock()
			return nil
		}
		l.hits[model] = w
		wait := w[0].Add(time.Minute).Sub(now) + 10*time.Millisecond
		l.mu.Unlock()
		if !deadline.IsZero() && now.Add(wait).After(deadline) {
			return ErrRateLimited
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// ---- 3. per-model "daily quota exhausted" state ----

var (
	exhaustedMu sync.Mutex
	exhausted   = map[string]time.Time{}
)

func pacific() *time.Location {
	if loc, err := time.LoadLocation("America/Los_Angeles"); err == nil {
		return loc
	}
	return time.FixedZone("PST", -8*3600)
}

// nextPacificMidnight is when Google resets per-day quotas.
func nextPacificMidnight(now time.Time) time.Time {
	p := now.In(pacific())
	return time.Date(p.Year(), p.Month(), p.Day()+1, 0, 0, 0, 0, p.Location())
}

func markExhausted(model string, now time.Time) {
	exhaustedMu.Lock()
	exhausted[model] = nextPacificMidnight(now)
	exhaustedMu.Unlock()
}

// QuotaExhausted reports whether model's free daily quota was used up (until Google's reset).
func QuotaExhausted(model string) bool {
	exhaustedMu.Lock()
	defer exhaustedMu.Unlock()
	until, ok := exhausted[model]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(exhausted, model)
		return false
	}
	return true
}

// ---- 2. daily caps for bulk purposes ----

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var (
	memUsedMu sync.Mutex
	memUsed   = map[string]int{} // "2026-12-04|news" → calls (when the client has no DB to count from)
)

func istDay(now time.Time) string {
	return now.In(time.FixedZone("IST", 5*3600+1800)).Format("2006-01-02")
}

func (c *Client) usedToday(ctx context.Context, group string) int {
	if q, ok := c.db.(rowQuerier); ok {
		var n int
		err := q.QueryRow(ctx, `select count(*)::int from ai_usage where usage_date = (now() at time zone 'Asia/Kolkata')::date
			and model like 'gemini%' and purpose = any($1)`, groupPurposes(group)).Scan(&n)
		if err == nil {
			return n
		}
	}
	memUsedMu.Lock()
	defer memUsedMu.Unlock()
	return memUsed[istDay(time.Now())+"|"+group]
}

func countMem(group string) {
	if group == "" {
		return
	}
	memUsedMu.Lock()
	memUsed[istDay(time.Now())+"|"+group]++
	memUsedMu.Unlock()
}

// DailyCallsLeft returns how many calls a capped bulk purpose (impact, news_match, signal_explain) may
// still make today. capped=false means no cap applies (Claude, or an uncapped purpose).
func (c *Client) DailyCallsLeft(ctx context.Context, purpose string) (left int, capped bool) {
	if c == nil || c.provider != ProviderGemini {
		return 0, false
	}
	limit, ok := DailyCap(purpose)
	if !ok {
		return 0, false
	}
	left = limit - c.usedToday(ctx, capGroup(purpose))
	if left < 0 {
		left = 0
	}
	return left, true
}
