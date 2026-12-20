package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/db"
)

type fakeStore struct {
	last  pgtype.Timestamptz
	rows  []db.FailedJobsSinceRow
	since time.Time
}

func (f *fakeStore) LastJobRunAt(context.Context, db.LastJobRunAtParams) (pgtype.Timestamptz, error) {
	return f.last, nil
}
func (f *fakeStore) FailedJobsSince(_ context.Context, a db.FailedJobsSinceParams) ([]db.FailedJobsSinceRow, error) {
	f.since = a.Since.Time
	return f.rows, nil
}

type fakeSender struct{ msgs []string }

func (f *fakeSender) Send(_ context.Context, _ string, text string) error {
	f.msgs = append(f.msgs, text)
	return nil
}

func TestNotifyFailures(t *testing.T) {
	ist, _ := time.LoadLocation("Asia/Kolkata")
	now := time.Date(2026, 12, 1, 13, 40, 0, 0, time.UTC)
	errText := "HTTP 403 from NSE\ntraceback..."
	st := &fakeStore{rows: []db.FailedJobsSinceRow{{JobName: "bhavcopy", Runner: "python", Error: &errText,
		FinishedAt: pgtype.Timestamptz{Time: now.Add(-time.Minute), Valid: true}}}}
	s := &fakeSender{}
	n, _, err := NotifyFailures(context.Background(), st, s, "42", now, ist)
	if err != nil || n != 1 || len(s.msgs) != 1 {
		t.Fatalf("n=%d err=%v msgs=%v", n, err, s.msgs)
	}
	if !st.since.Equal(now.Add(-15 * time.Minute)) {
		t.Errorf("first run should look back 15 min, got %v", st.since)
	}
	if !strings.Contains(s.msgs[0], "bhavcopy (python) 1 Dec 19:09 — HTTP 403 from NSE") || strings.Contains(s.msgs[0], "traceback") {
		t.Errorf("message = %q", s.msgs[0])
	}

	// Subsequent run: looks back to the previous successful notifier run; nothing failed → no message.
	st.last = pgtype.Timestamptz{Time: now.Add(-5 * time.Minute), Valid: true}
	st.rows = nil
	s.msgs = nil
	n, _, _ = NotifyFailures(context.Background(), st, s, "42", now, ist)
	if n != 0 || len(s.msgs) != 0 || !st.since.Equal(now.Add(-5*time.Minute)) {
		t.Fatalf("n=%d msgs=%v since=%v", n, s.msgs, st.since)
	}
}

func TestTelegramSend(t *testing.T) {
	var calls []map[string]any
	rejectHTML := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botTOKEN/sendMessage" {
			http.NotFound(w, r)
			return
		}
		var got map[string]any
		_ = json.NewDecoder(r.Body).Decode(&got)
		calls = append(calls, got)
		if rejectHTML && got["parse_mode"] == "HTML" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	text := "⚠️ PreBell: 1 job failed\n• bhavcopy (go) 3 Dec 18:05 — timeout <30s> & retry"
	if err := (Telegram{Token: "TOKEN", BaseURL: srv.URL}).Send(context.Background(), "42", text); err != nil {
		t.Fatal(err)
	}
	want := "🚨 <b>PreBell: 1 job failed</b>\n<i>Admin notice · see job_run for details</i>\n\n" +
		"❌ <b>bhavcopy</b> · go · 3 Dec 18:05\n<code>timeout &lt;30s&gt; &amp; retry</code>"
	if len(calls) != 1 || calls[0]["chat_id"] != "42" || calls[0]["parse_mode"] != "HTML" || calls[0]["text"] != want {
		t.Fatalf("payload %v", calls)
	}
	// Telegram refuses the markup → the plain text goes out instead
	calls, rejectHTML = nil, true
	if err := (Telegram{Token: "TOKEN", BaseURL: srv.URL}).Send(context.Background(), "42", text); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[1]["parse_mode"] != nil || calls[1]["text"] != text {
		t.Fatalf("plain fallback %v", calls)
	}
}
