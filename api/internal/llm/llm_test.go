package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeExec struct {
	mu   sync.Mutex
	args [][]any
}

func (f *fakeExec) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.args = append(f.args, args)
	return pgconn.CommandTag{}, nil
}

func TestDoFallbackOnlyOnSonnetAndUsageLogged(t *testing.T) {
	var bodies []map[string]any
	var betas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		betas = append(betas, r.Header.Get("anthropic-beta"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"` + b["model"].(string) + `",
			"content":[{"type":"text","text":"{\"ok\": true}"}],"stop_reason":"end_turn",
			"usage":{"input_tokens":200,"output_tokens":50}}`))
	}))
	defer srv.Close()
	ex := &fakeExec{}
	c := NewWithOptions(ex, option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0))

	var out struct{ OK bool }
	r, err := c.DoJSON(context.Background(), Call{Model: ModelFast, User: "x", Purpose: "signal_explain"}, &out)
	if err != nil || !out.OK || r.Usage.TokensIn != 200 {
		t.Fatalf("haiku: %v %+v %+v", err, out, r)
	}
	if _, err := c.Complete(context.Background(), ModelChat, "sys", "hello", 100); err != nil {
		t.Fatal(err)
	}
	if bodies[0]["fallbacks"] != nil || strings.Contains(betas[0], "server-side-fallback") {
		t.Fatalf("haiku must not request fallback: %v %q", bodies[0]["fallbacks"], betas[0])
	}
	if bodies[1]["fallbacks"] != "default" || !strings.Contains(betas[1], "server-side-fallback-2026-07-01") {
		t.Fatalf("sonnet fallback missing: %v %q", bodies[1]["fallbacks"], betas[1])
	}
	if len(ex.args) != 2 || ex.args[0][1] != ModelFast || ex.args[0][2] != "signal_explain" {
		t.Fatalf("usage rows = %v", ex.args)
	}
}

func TestNewNotConfigured(t *testing.T) {
	clearAIEnv(t)
	if _, err := New(nil); err != ErrNotConfigured {
		t.Fatalf("want ErrNotConfigured, got %v", err)
	}
	var nilClient *Client
	if _, err := nilClient.Do(context.Background(), Call{}); err != ErrNotConfigured {
		t.Fatal("nil client must report not configured")
	}
}
