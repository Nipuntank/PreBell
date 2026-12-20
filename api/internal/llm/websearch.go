package llm

// Web search for the Gemini provider.
//
// Google Search grounding (the built-in {"type":"google_search"} tool) is "Not available" on the
// Gemini free tier for every model a new key can use (verified 2026-12: the Interactions API answers
// 429 "You exceeded your current quota" on the first grounded request; gemini-2.5-flash-lite, the old
// free grounding model, is "no longer available to new users"). So by default the model gets a
// `web_search` FUNCTION backed by a Google News RSS search (same feed the news job reads, no key,
// no model quota), which returns dated headlines + links; those links are the answer's sources.
// GEMINI_WEB_SEARCH=google switches to built-in grounding (paid keys; billed per search query).

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"prebell/api/internal/news"
)

// WebSearchToolName is the function the model calls to search the web.
const WebSearchToolName = "web_search"

// WebSearchTool declares the web_search function.
func WebSearchTool() GeminiTool {
	return FunctionTool(WebSearchToolName,
		"Search recent web news (Google News, India) for facts our own database lacks. Returns dated headlines with their site and link. Use sparingly; keep queries short, e.g. 'Infosys Q3 results' or 'Nifty today'.",
		map[string]any{"type": "object", "required": []string{"query"},
			"properties": map[string]any{"query": map[string]any{"type": "string",
				"description": "What to search for, e.g. 'Infosys Q3 FY27 results' (add 'India' / 'NSE' when useful)"}}})
}

// GeminiGoogleSearch reports whether built-in Google Search grounding is enabled (GEMINI_WEB_SEARCH=google).
func GeminiGoogleSearch() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("GEMINI_WEB_SEARCH")), "google")
}

func defaultSearchURL(q string) string { return news.GoogleNewsURL(q) }

// SearchItem is one web search hit.
type SearchItem struct {
	Title     string `json:"title"`
	Site      string `json:"site,omitempty"`
	Published string `json:"published,omitempty"` // "2 Dec 2026 15:04 IST"
	URL       string `json:"url"`
}

var istLoc = time.FixedZone("IST", 5*3600+1800)

// NewsSearch searches Google News (India, English) and returns up to n hits, newest first among the
// most relevant ones.
func (c *Client) NewsSearch(ctx context.Context, query string, n int) ([]SearchItem, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}
	u := defaultSearchURL(query)
	if c != nil && c.gem != nil && c.gem.searchURL != nil {
		u = c.gem.searchURL(query)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := news.NewFetcher().Get(ctx, u, "", "", nil)
	if err != nil {
		return nil, err
	}
	if resp.Status != 200 {
		return nil, fmt.Errorf("news search HTTP %d", resp.Status)
	}
	items, err := news.ParseFeed(resp.Body, "google_news", istLoc)
	if err != nil {
		return nil, err
	}
	if len(items) > 15 {
		items = items[:15] // keep the most relevant, then show the newest of those first
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].PublishedAt.After(items[j].PublishedAt) })
	if len(items) > n {
		items = items[:n]
	}
	out := make([]SearchItem, 0, len(items))
	for _, it := range items {
		s := SearchItem{Title: it.Title, Site: it.Publisher, URL: it.URL}
		if !it.PublishedAt.IsZero() {
			s.Published = it.PublishedAt.In(istLoc).Format("2 Jan 2006 15:04 IST")
		}
		out = append(out, s)
	}
	return out, nil
}

// SearchSources turns hits into answer sources ("Title — Site").
func SearchSources(items []SearchItem) []Source {
	out := make([]Source, 0, len(items))
	for _, it := range items {
		t := it.Title
		if it.Site != "" && !strings.Contains(t, it.Site) {
			t += " — " + it.Site
		}
		out = append(out, Source{URL: it.URL, Title: t})
	}
	return out
}

// SearchDigest is a short dated list of hits for the model.
func SearchDigest(items []SearchItem) string {
	if len(items) == 0 {
		return "No recent news found for this query."
	}
	var sb strings.Builder
	for i, it := range items {
		fmt.Fprintf(&sb, "%d. %s", i+1, it.Title)
		if it.Site != "" {
			fmt.Fprintf(&sb, " (%s", it.Site)
			if it.Published != "" {
				fmt.Fprintf(&sb, ", %s", it.Published)
			}
			sb.WriteString(")")
		} else if it.Published != "" {
			fmt.Fprintf(&sb, " (%s)", it.Published)
		}
		sb.WriteString("\n")
	}
	return strings.TrimSpace(sb.String())
}
