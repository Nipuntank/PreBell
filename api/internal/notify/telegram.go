// Package notify sends Telegram messages. Phase 1 uses it only for admin job-failure alerts;
// Phase 3 builds user alerts on top of the same Sender.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/db"
	"prebell/api/internal/telegram"
)

type Sender interface {
	Send(ctx context.Context, chatID, text string) error
}

// Telegram is a Bot API sender. Empty Token → callers treat Telegram as disabled.
type Telegram struct {
	Token   string
	BaseURL string // default https://api.telegram.org
	HTTP    *http.Client
}

// Send delivers a plain-text notice (the job-failure report) laid out as Telegram HTML — the same
// layout the alert engine uses for job_failure (telegram.FormatAlertKind). If Telegram rejects the
// markup (400 "can't parse entities") it resends the plain text, so the notice is never lost.
func (t Telegram) Send(ctx context.Context, chatID, text string) error {
	html, _ := telegram.FormatAlertKind(telegram.Config{}, "job_failure", "critical", text, nil)
	err := t.send(ctx, map[string]any{"chat_id": chatID, "text": html, "parse_mode": "HTML", "disable_web_page_preview": true})
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "http 400") && strings.Contains(strings.ToLower(err.Error()), "parse") {
		return t.send(ctx, map[string]any{"chat_id": chatID, "text": text, "disable_web_page_preview": true})
	}
	return err
}

func (t Telegram) send(ctx context.Context, msg map[string]any) error {
	base := t.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	hc := t.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	body, _ := json.Marshal(msg)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+t.Token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: %w", err) // token is in the URL; never log the raw request
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("telegram: http %d: %s", resp.StatusCode, b)
	}
	return nil
}

// NotifierJob is the job_run name of the failure notifier (its own runs are excluded from alerts).
const NotifierJob = "job_failure_notifier"

type FailureStore interface {
	LastJobRunAt(ctx context.Context, arg db.LastJobRunAtParams) (pgtype.Timestamptz, error)
	FailedJobsSince(ctx context.Context, arg db.FailedJobsSinceParams) ([]db.FailedJobsSinceRow, error)
}

// NotifyFailures messages the admin about job runs that failed since the notifier's last successful run
// (or the last 15 minutes on first run). Returns the number of failures reported.
func NotifyFailures(ctx context.Context, st FailureStore, s Sender, chatID string, now time.Time, loc *time.Location) (int, map[string]any, error) {
	last, err := st.LastJobRunAt(ctx, db.LastJobRunAtParams{JobName: NotifierJob, Status: "ok"})
	if err != nil {
		return 0, nil, err
	}
	since := now.Add(-15 * time.Minute)
	if last.Valid && last.Time.After(since.Add(-24*time.Hour)) {
		since = last.Time // catch up at most one day after downtime
	}
	failed, err := st.FailedJobsSince(ctx, db.FailedJobsSinceParams{
		Since: pgtype.Timestamptz{Time: since, Valid: true}, Exclude: NotifierJob,
	})
	if err != nil {
		return 0, nil, err
	}
	if len(failed) == 0 {
		return 0, map[string]any{"since": since}, nil
	}
	if err := s.Send(ctx, chatID, FormatFailures(failed, loc)); err != nil {
		return 0, nil, err
	}
	return len(failed), map[string]any{"since": since, "reported": len(failed)}, nil
}

// FormatFailures builds one message for all failures (first line of each error, trimmed).
func FormatFailures(rows []db.FailedJobsSinceRow, loc *time.Location) string {
	var b strings.Builder
	if len(rows) == 1 {
		b.WriteString("⚠️ PreBell: 1 job failed\n")
	} else {
		fmt.Fprintf(&b, "⚠️ PreBell: %d jobs failed\n", len(rows))
	}
	for i, r := range rows {
		if i == 10 {
			fmt.Fprintf(&b, "… and %d more\n", len(rows)-10)
			break
		}
		msg := ""
		if r.Error != nil {
			msg, _, _ = strings.Cut(strings.TrimSpace(*r.Error), "\n")
			if len(msg) > 200 {
				msg = msg[:200] + "…"
			}
		}
		at := ""
		if r.FinishedAt.Valid {
			at = r.FinishedAt.Time.In(loc).Format("2 Jan 15:04")
		}
		fmt.Fprintf(&b, "• %s (%s) %s — %s\n", r.JobName, r.Runner, at, msg)
	}
	return strings.TrimRight(b.String(), "\n")
}
