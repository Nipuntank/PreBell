package news

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"
)

// UserAgent is a normal desktop browser string; several Indian news sites reject Go's default UA.
const UserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Feed is one RSS source.
type Feed struct {
	Key    string // news_source_state key, e.g. "rss:et_markets"
	Source string // news_item.source
	URL    string
}

// Feeds lists the RSS feeds read every 15 minutes (confirmed 2026-12-01, see docs/data-sources.md).
// Moneycontrol's own /rss/*.xml feeds answer 403 to non-browser clients, so Moneycontrol stories
// come from a Google News "site:moneycontrol.com" search feed instead.
var Feeds = []Feed{
	{"rss:et_markets", "et_markets", "https://economictimes.indiatimes.com/markets/rssfeeds/1977021501.cms"},
	{"rss:et_stocks", "et_markets", "https://economictimes.indiatimes.com/markets/stocks/rssfeeds/2146842.cms"},
	{"rss:bs_markets", "bs", "https://www.business-standard.com/rss/markets-106.rss"},
	{"rss:bs_companies", "bs", "https://www.business-standard.com/rss/companies-101.rss"},
	{"rss:mint_markets", "mint", "https://www.livemint.com/rss/markets"},
	{"rss:mint_companies", "mint", "https://www.livemint.com/rss/companies"},
	{"rss:moneycontrol", "moneycontrol", GoogleNewsURL("site:moneycontrol.com stocks when:1d")},
}

// GoogleNewsURL builds a Google News RSS search URL for India/English.
func GoogleNewsURL(q string) string {
	return "https://news.google.com/rss/search?q=" + url.QueryEscape(q) + "&hl=en-IN&gl=IN&ceid=IN:en"
}

// Fetcher is a polite HTTP client: browser UA, conditional GET, small body cap, cookie jar.
type Fetcher struct {
	HC *http.Client
}

func NewFetcher() *Fetcher {
	jar, _ := cookiejar.New(nil)
	return &Fetcher{HC: &http.Client{Timeout: 25 * time.Second, Jar: jar}}
}

// Response of a conditional GET. NotModified = 304 (body empty).
type Response struct {
	Status       int
	Body         []byte
	ETag         string
	LastModified string
	NotModified  bool
}

// Get fetches url with optional If-None-Match / If-Modified-Since and extra headers.
func (f *Fetcher) Get(ctx context.Context, u, etag, lastMod string, hdr map[string]string) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/rss+xml, application/xml;q=0.9, */*;q=0.8")
	req.Header.Set("Accept-Language", "en-IN,en;q=0.9")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastMod != "" {
		req.Header.Set("If-Modified-Since", lastMod)
	}
	resp, err := f.HC.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out := &Response{Status: resp.StatusCode, ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}
	if resp.StatusCode == http.StatusNotModified {
		out.NotModified = true
		return out, nil
	}
	out.Body, err = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return out, fmt.Errorf("http_%d", resp.StatusCode)
	}
	return out, nil
}

// NSE's website + JSON API moved to www.nseindia.in (nseindia.com redirects API calls there).
const (
	NSEWeb = "https://www.nseindia.in"
)

// NSEClient warms up once (the homepage sets the cookies the API needs, even when it answers 403)
// and then calls /api/... with a Referer, like the website does.
type NSEClient struct {
	F    *Fetcher
	once sync.Once
}

func (n *NSEClient) warm(ctx context.Context) {
	n.once.Do(func() {
		_, _ = n.F.Get(ctx, NSEWeb+"/", "", "", map[string]string{"Accept": "text/html"})
		time.Sleep(time.Second)
	})
}

// API GETs an NSE JSON endpoint path such as "/api/corporate-announcements?index=equities".
func (n *NSEClient) API(ctx context.Context, path, refererPath string) ([]byte, error) {
	n.warm(ctx)
	r, err := n.F.Get(ctx, NSEWeb+path, "", "", map[string]string{
		"Accept": "application/json, text/plain, */*", "Referer": NSEWeb + refererPath,
	})
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(strings.TrimSpace(string(r.Body[:min(len(r.Body), 1)])), "[") &&
		!strings.HasPrefix(strings.TrimSpace(string(r.Body[:min(len(r.Body), 1)])), "{") {
		return nil, fmt.Errorf("nse: non-JSON response (%d bytes)", len(r.Body))
	}
	return r.Body, nil
}
