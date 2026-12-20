package alerts

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- quiet hours ----------

// InQuiet reports whether local time t (IST) falls inside [from, to) minutes-after-midnight.
// from > to is an overnight window (22:30–07:30). from == to means no quiet hours.
func InQuiet(t time.Time, from, to int) bool {
	if from == to {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

// QuietEnd is the next moment (after t, same zone) when the quiet window [from, to) ends.
func QuietEnd(t time.Time, from, to int) time.Time {
	end := time.Date(t.Year(), t.Month(), t.Day(), to/60, to%60, 0, 0, t.Location())
	if !end.After(t) {
		end = end.AddDate(0, 0, 1)
	}
	return end
}

// ---------- routing decision ----------

// Decision actions.
const (
	ActSend   = "send"
	ActHold   = "hold"   // stay queued until NotBefore (quiet hours)
	ActDigest = "digest" // status digested → next brief
	ActMute   = "mute"   // status muted (dropped)
)

// MaxQueueAge: anything still queued after this goes to the brief instead (status digested, reason expired).
const MaxQueueAge = 24 * time.Hour

type EventInfo struct {
	Kind      string
	Severity  string
	CreatedAt time.Time
}

type Decision struct {
	Action    string
	Reason    string
	NotBefore time.Time
}

// Decide applies a user's settings to one queued event (§19 flow). now must be in IST.
// sentToday = instant messages already sent today; symbolMuted = the event's instrument is muted.
func Decide(ev EventInfo, st Settings, linked bool, symbolMuted bool, sentToday int, now time.Time) Decision {
	if now.Sub(ev.CreatedAt) > MaxQueueAge {
		return Decision{Action: ActDigest, Reason: "expired"}
	}
	if ev.Kind == KindJobFailure { // admin alert: skip user preferences, still needs a link
		if !linked {
			return Decision{Action: ActDigest, Reason: "not_linked"}
		}
		return Decision{Action: ActSend}
	}
	route := st.Routing[ev.Kind]
	switch {
	case route == "off":
		return Decision{Action: ActMute, Reason: "routing_off"}
	case symbolMuted:
		return Decision{Action: ActMute, Reason: "muted_symbol"}
	case ev.Severity == "digest":
		return Decision{Action: ActDigest, Reason: "digest"}
	case route == "brief":
		return Decision{Action: ActDigest, Reason: "routing_brief"}
	case !linked:
		return Decision{Action: ActDigest, Reason: "not_linked"}
	case !st.Enabled:
		return Decision{Action: ActDigest, Reason: "channel_off"}
	case st.MutedUntil != nil && st.MutedUntil.After(now):
		return Decision{Action: ActDigest, Reason: "muted"}
	}
	critical := ev.Severity == "critical"
	if InQuiet(now, st.QuietFrom, st.QuietTo) && !(critical && st.CriticalInQuiet) {
		return Decision{Action: ActHold, Reason: "quiet_hours", NotBefore: QuietEnd(now, st.QuietFrom, st.QuietTo)}
	}
	if !critical && st.DailyCap >= 0 && sentToday >= st.DailyCap {
		return Decision{Action: ActDigest, Reason: "daily_cap"}
	}
	return Decision{Action: ActSend}
}

// Backoff for failed sends: 1 min, 5 min (then the 3rd failure is final).
const MaxAttempts = 3

func Backoff(attempt int) time.Duration {
	switch attempt {
	case 1:
		return time.Minute
	case 2:
		return 5 * time.Minute
	}
	return 25 * time.Minute
}

// ---------- thresholds and follow-ups ----------

// Levels for a two-tier rule: normal, critical, and a follow-up at 2× critical. A starred rule
// (critical <= 0) gets normal and 2× normal.
func Levels(normal, critical float64) []float64 {
	if normal <= 0 {
		return nil
	}
	if critical <= normal {
		return []float64{normal, 2 * normal}
	}
	return []float64{normal, critical, 2 * critical}
}

// NextLevel returns the highest level crossed by |move| if it is above every level already alerted
// today (done). This gives "one per instrument per threshold per day; a follow-up only when the move
// crosses the next threshold".
func NextLevel(levels []float64, move float64, done []float64) (float64, bool) {
	abs := math.Abs(move)
	best := -1.0
	for _, l := range levels {
		if abs+1e-9 >= l && l > best {
			best = l
		}
	}
	if best < 0 {
		return 0, false
	}
	for _, d := range done {
		if d+1e-9 >= best {
			return 0, false
		}
	}
	return best, true
}

// LevelKey formats a level for a dedupe key ("3", "1.5").
func LevelKey(l float64) string { return strconv.FormatFloat(l, 'f', -1, 64) }

// DoneLevels parses levels out of existing dedupe keys "<prefix><level>" (prefix ends with ':').
func DoneLevels(keys []string, prefix string) []float64 {
	var out []float64
	for _, k := range keys {
		if rest, ok := strings.CutPrefix(k, prefix); ok && !strings.Contains(rest, ":") {
			if f, err := strconv.ParseFloat(rest, 64); err == nil {
				out = append(out, f)
			}
		}
	}
	sort.Float64s(out)
	return out
}

// ---------- rate limiter ----------

// Limiter spaces sends: at most one message per PerChat per chat and one per Global overall
// (Telegram: ~1 msg/s per chat, ~30/s total; we use 25/s).
type Limiter struct {
	PerChat time.Duration
	Global  time.Duration
	mu      sync.Mutex
	chat    map[int64]time.Time
	global  time.Time
}

func NewLimiter() *Limiter {
	return &Limiter{PerChat: time.Second, Global: 40 * time.Millisecond, chat: map[int64]time.Time{}}
}

// Reserve books the next slot for chatID at or after now and returns how long to wait for it.
func (l *Limiter) Reserve(chatID int64, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.chat == nil {
		l.chat = map[int64]time.Time{}
	}
	at := now
	if next := l.chat[chatID]; next.After(at) {
		at = next
	}
	if l.global.After(at) {
		at = l.global
	}
	l.chat[chatID] = at.Add(l.PerChat)
	// the global pointer advances by one slot per reservation (not to this chat's slot), so a chat
	// waiting out its own 1 s does not hold up other chats
	g := l.global
	if g.Before(now) {
		g = now
	}
	l.global = g.Add(l.Global)
	return at.Sub(now)
}

// Wait blocks until chatID may send.
func (l *Limiter) Wait(ctx context.Context, chatID int64) error {
	d := l.Reserve(chatID, time.Now())
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Shared is the process-wide limiter (engine + briefs + bot replies to many chats).
var Shared = NewLimiter()
