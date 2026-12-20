package impact

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"prebell/api/internal/llm"
	"prebell/api/internal/news"
)

// fakeGemini answers POST /v1beta/interactions with the given text as the model's JSON reply.
func fakeGemini(t *testing.T, reply string) (*llm.Client, *captured, *[]string) {
	t.Helper()
	t.Setenv("GEMINI_RPM", "1000")
	for _, k := range []string{"GEMINI_MODEL_FAST", "GEMINI_MODEL_CHAT", "GEMINI_DAILY_CAP_NEWS"} {
		t.Setenv(k, "")
	}
	c := &captured{}
	var paths []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		c.bodies = append(c.bodies, m)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed", "model": m["model"],
			"steps": []any{map[string]any{"type": "thought", "signature": "c2ln"},
				map[string]any{"type": "model_output", "content": []any{map[string]any{"type": "text", "text": reply}}}},
			"usage": map[string]any{"total_input_tokens": 1200, "total_output_tokens": 300},
		})
	}))
	t.Cleanup(srv.Close)
	cl, err := llm.NewGemini(nil, llm.GeminiConfig{APIKey: "fake-test-key", BaseURL: srv.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	return cl, c, &paths
}

func TestGeminiAnalyst(t *testing.T) {
	a := goodAnalysis()
	a.Horizon = "today"
	reply, _ := json.Marshal(a)
	cl, cap, paths := fakeGemini(t, string(reply))
	an := &AIAnalyst{C: cl}
	in := Input{Title: "BAT exits ITC Hotels", EventType: news.EvBlockDeal, Importance: 3, PublishedAt: at("2026-12-01 19:00"),
		Session: Session{Horizon: "next_session", NextSession: at("2026-12-02 00:00")}, Context: Context{Symbol: "ITCHOTELS"}}
	out, model, err := an.Analyse(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if model != llm.DefaultGeminiFast || out.Horizon != "next_session" || (*paths)[0] != "/v1beta/interactions" ||
		cap.bodies[0]["model"] != llm.DefaultGeminiFast {
		t.Fatalf("model %s horizon %s path %s", model, out.Horizon, (*paths)[0])
	}
	rf, _ := cap.bodies[0]["response_format"].(map[string]any)
	schema, _ := json.Marshal(rf["schema"])
	if rf["mime_type"] != "application/json" || !strings.Contains(string(schema), `"action_hint"`) {
		t.Fatalf("structured output missing: %v", rf)
	}
	in.Importance = 5 // chat tier
	if _, model, err = an.Analyse(context.Background(), in); err != nil || model != llm.DefaultGeminiChat ||
		cap.bodies[1]["model"] != llm.DefaultGeminiChat {
		t.Fatalf("%s %v", model, err)
	}

	// invalid JSON values are rejected by the same validation as Claude
	bcl, _, _ := fakeGemini(t, `{"direction":"sideways"}`)
	if _, _, err := (&AIAnalyst{C: bcl}).Analyse(context.Background(), in); err == nil {
		t.Fatal("invalid analysis accepted")
	}

	// ResolveAmbiguous on Gemini keeps only candidate ids
	rcl, _, _ := fakeGemini(t, `{"ids":[11, 999]}`)
	ids, err := (&AIAnalyst{C: rcl}).ResolveAmbiguous(context.Background(), "Tata Steel arm wins order",
		[]news.Instrument{{ID: 11, Name: "Tata Steel Limited", Symbol: "TATASTEEL"}, {ID: 12, Name: "Tata Power", Symbol: "TATAPOWER"}})
	if err != nil || len(ids) != 1 || ids[0] != 11 {
		t.Fatalf("%v %v", ids, err)
	}
}
