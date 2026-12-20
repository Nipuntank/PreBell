package news

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/auth"
	"prebell/api/internal/config"
	"prebell/api/internal/db"
	"prebell/api/internal/modules"
	"prebell/api/internal/modules/modtest"
)

func strPtr(s string) *string { return &s }

func TestGistPriority(t *testing.T) {
	// 1. AI impact summary wins over the feed description.
	it := feedItem{Kind: "news", Title: "Infosys wins deal", detail: strPtr("<p>Feed text about the deal.</p>"),
		Impacts: []impactChip{{Summary: strPtr("AI: the deal adds ~2% to revenue.")}}}
	if g, src := gistOf(&it); g == nil || *g != "AI: the deal adds ~2% to revenue." || src != "ai" {
		t.Fatalf("ai first: %v %q", g, src)
	}
	// 2. Feed description, HTML stripped.
	it.Impacts = nil
	if g, src := gistOf(&it); g == nil || *g != "Feed text about the deal." || src != "feed" {
		t.Fatalf("feed: %v %q", g, src)
	}
	// A description that only repeats the title adds nothing.
	it.detail = strPtr("Infosys wins deal.")
	if g, _ := gistOf(&it); g != nil {
		t.Fatalf("title echo should be dropped: %q", *g)
	}
	// 3. Filings: body, else humanised category + subject.
	f := feedItem{Kind: "filing", Title: "Board meeting on 5 Dec", Category: strPtr("board_meeting_scheduled")}
	if g, src := gistOf(&f); g == nil || *g != "Board meeting scheduled: Board meeting on 5 Dec" || src != "filing" {
		t.Fatalf("filing category: %v %q", g, src)
	}
	f.detail = strPtr("To consider the results for the quarter.")
	if g, src := gistOf(&f); g == nil || *g != "To consider the results for the quarter." || src != "filing" {
		t.Fatalf("filing body: %v %q", g, src)
	}
}

func TestClipLength(t *testing.T) {
	long := strings.Repeat("word ", 200)
	g := Clip(&long)
	if g == nil || !strings.HasSuffix(*g, "…") || len([]rune(*g)) > gistMax+1 || strings.Contains(*g, "wo…") {
		t.Fatalf("clip: %d %q", len([]rune(*g)), (*g)[len(*g)-10:])
	}
	empty := "  <br/> "
	if Clip(&empty) != nil {
		t.Fatal("blank → nil")
	}
}

// The feed carries a gist for items that have stored text (read-only against the local DB).
func TestFeedHasGist(t *testing.T) {
	pool := modtest.Pool(t)
	defer pool.Close()
	var n int
	if err := pool.QueryRow(context.Background(), `select count(*) from news_item where coalesce(description, '') <> ''`).Scan(&n); err != nil || n == 0 {
		t.Skip("no news with descriptions")
	}
	loc, _ := time.LoadLocation("Asia/Kolkata")
	s := &handlers{&modules.Deps{Cfg: &config.Config{Location: loc}, Pool: pool, Q: db.New(pool)}}
	req := httptest.NewRequest(http.MethodGet, "/api/news?filter=all&limit=100", nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: uuid.New()}))
	rec := httptest.NewRecorder()
	s.feed(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Items []struct {
			Gist       *string `json:"gist"`
			GistSource string  `json:"gistSource"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	with := 0
	for _, it := range page.Items {
		if it.Gist != nil {
			with++
			if it.GistSource == "" {
				t.Fatal("gist without source")
			}
		}
	}
	if len(page.Items) > 0 && with == 0 {
		t.Fatal("no gists in the feed")
	}
}
