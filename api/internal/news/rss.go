// Package news fetches market news (RSS, Google News) and exchange filings (NSE, BSE), de-duplicates
// them, matches them to instruments with a name/symbol dictionary and classifies the event type with
// code rules. AI (summary, impact) lives in internal/impact and is optional.
//
// Every source is its own small adapter: rss.go (RSS 2.0 + Atom), nse.go, bse.go, gnews.go.
// Feed URLs and quirks are documented in docs/data-sources.md.
package news

import (
	"bytes"
	"encoding/xml"
	"html"
	"io"
	"regexp"
	"strings"
	"time"
)

// Item is one parsed feed entry, before it is stored.
type Item struct {
	Source      string // et_markets | moneycontrol | bs | mint | google_news
	URL         string
	Title       string
	Description string
	Publisher   string // Google News: the site after " - " in the title
	PublishedAt time.Time
	GUID        string
}

type rssDoc struct {
	Channel struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			GUID        string `xml:"guid"`
			Description string `xml:"description"`
			PubDate     string `xml:"pubDate"`
			Date        string `xml:"http://purl.org/dc/elements/1.1/ date"`
			Source      struct {
				Text string `xml:",chardata"`
				URL  string `xml:"url,attr"`
			} `xml:"source"`
		} `xml:"item"`
	} `xml:"channel"`
}

type atomDoc struct {
	Entries []struct {
		Title string `xml:"title"`
		Links []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
		ID        string `xml:"id"`
		Summary   string `xml:"summary"`
		Content   string `xml:"content"`
		Updated   string `xml:"updated"`
		Published string `xml:"published"`
	} `xml:"entry"`
}

// ParseFeed reads RSS 2.0 or Atom. Items without a link or title are dropped. Times without a
// zone are read in loc (IST).
func ParseFeed(body []byte, source string, loc *time.Location) ([]Item, error) {
	body = bytes.TrimSpace(body)
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = false
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) {
		return r, nil // feeds we read are UTF-8; tolerate odd charset labels
	}
	if bytes.Contains(body[:min(len(body), 400)], []byte("<feed")) {
		var a atomDoc
		if err := dec.Decode(&a); err != nil {
			return nil, err
		}
		out := make([]Item, 0, len(a.Entries))
		for _, e := range a.Entries {
			link := ""
			for _, l := range e.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					link = l.Href
					break
				}
			}
			ts := e.Published
			if ts == "" {
				ts = e.Updated
			}
			desc := e.Summary
			if desc == "" {
				desc = e.Content
			}
			if it, ok := newItem(source, link, e.Title, desc, "", ts, e.ID, loc); ok {
				out = append(out, it)
			}
		}
		return out, nil
	}
	var r rssDoc
	if err := dec.Decode(&r); err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(r.Channel.Items))
	for _, e := range r.Channel.Items {
		ts := e.PubDate
		if ts == "" {
			ts = e.Date
		}
		if it, ok := newItem(source, e.Link, e.Title, e.Description, strings.TrimSpace(e.Source.Text), ts, e.GUID, loc); ok {
			out = append(out, it)
		}
	}
	return out, nil
}

func newItem(source, link, title, desc, publisher, ts, guid string, loc *time.Location) (Item, bool) {
	link = strings.TrimSpace(link)
	title = CleanText(title)
	if link == "" || title == "" {
		return Item{}, false
	}
	if source == "google_news" || strings.Contains(link, "news.google.com/") {
		// Google News titles end with " - Publisher"; keep the headline only.
		if publisher != "" && strings.HasSuffix(title, " - "+publisher) {
			title = strings.TrimSpace(strings.TrimSuffix(title, " - "+publisher))
		} else if i := strings.LastIndex(title, " - "); i > 20 {
			publisher = strings.TrimSpace(title[i+3:])
			title = strings.TrimSpace(title[:i])
		}
		desc = "" // Google's description is just the title + publisher again, as HTML
	}
	t, ok := ParseTime(ts, loc)
	if !ok {
		t = time.Now()
	}
	d := CleanText(desc)
	if len(d) > 1000 {
		d = d[:1000]
		d = strings.ToValidUTF8(d, "")
	}
	return Item{Source: source, URL: link, Title: title, Description: d, Publisher: publisher, PublishedAt: t, GUID: strings.TrimSpace(guid)}, true
}

var (
	tagRe   = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe = regexp.MustCompile(`\s+`)
)

// CleanText strips HTML tags and entities and collapses whitespace.
func CleanText(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, " ", " ")
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

var timeLayouts = []string{
	time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST",
	"Mon, 02 Jan 2006 15:04:05 -0700", "Mon,02 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04 -0700",
	time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "02 Jan 2006 15:04:05 -0700",
	"Mon, 02 Jan 2006 15:04:05", "2 Jan 2006 15:04:05",
}

// ParseTime tries the date formats seen in Indian news feeds (RFC 1123 with or without zone, ISO).
func ParseTime(s string, loc *time.Location) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	s = strings.Replace(s, " IST", " +0530", 1)
	for _, l := range timeLayouts {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
