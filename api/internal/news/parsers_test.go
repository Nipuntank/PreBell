package news

import (
	"os"
	"strings"
	"testing"
	"time"
)

var ist, _ = time.LoadLocation("Asia/Kolkata")

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRSSFixtures(t *testing.T) {
	cases := []struct {
		file, source string
		min          int
	}{
		{"et_stocks.xml", "et_markets", 40},
		{"bs_markets.xml", "bs", 30},
		{"mint_companies.xml", "mint", 30},
		{"gnews_infosys.xml", "google_news", 50},
	}
	for _, c := range cases {
		items, err := ParseFeed(read(t, c.file), c.source, ist)
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		if len(items) < c.min {
			t.Fatalf("%s: %d items, want ≥ %d", c.file, len(items), c.min)
		}
		for _, it := range items {
			if it.Title == "" || !strings.HasPrefix(it.URL, "http") {
				t.Fatalf("%s: bad item %+v", c.file, it)
			}
			if it.PublishedAt.Year() < 2020 || it.PublishedAt.After(time.Now().Add(48*time.Hour)) {
				t.Fatalf("%s: bad date %v for %q", c.file, it.PublishedAt, it.Title)
			}
			if strings.Contains(it.Title, "<") || strings.Contains(it.Description, "<a ") || strings.Contains(it.Title, "&amp;") {
				t.Fatalf("%s: html left in %q / %q", c.file, it.Title, it.Description)
			}
		}
		if c.source == "google_news" {
			for _, it := range items {
				if it.Publisher == "" || strings.HasSuffix(it.Title, " - "+it.Publisher) || it.Description != "" {
					t.Fatalf("google item not split: %+v", it)
				}
			}
		}
	}
}

func TestParseFeedAtomAndDates(t *testing.T) {
	atom := []byte(`<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><entry><title>Tata Steel Q2 &amp; more</title>
	<link rel="alternate" href="https://x.example/a"/><id>1</id><updated>2026-11-30T10:00:00+05:30</updated><summary>&lt;p&gt;Body&lt;/p&gt;</summary></entry></feed>`)
	items, err := ParseFeed(atom, "test", ist)
	if err != nil || len(items) != 1 {
		t.Fatalf("atom: %v %v", items, err)
	}
	if items[0].Title != "Tata Steel Q2 & more" || items[0].Description != "Body" {
		t.Fatalf("atom item %+v", items[0])
	}
	for _, s := range []string{"Tue, 01 Dec 2026 02:22:51 +0530", "Mon, 30 Nov 2026 20:47:41 GMT", "2026-11-30T10:00:00Z", "Mon, 30 Nov 2026 14:12:00 IST"} {
		if _, ok := ParseTime(s, ist); !ok {
			t.Errorf("date %q not parsed", s)
		}
	}
}

func TestParseNSEAnnouncements(t *testing.T) {
	fs, err := ParseNSEAnnouncements(read(t, "nse_announcements.json"), ist)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 25 {
		t.Fatalf("got %d", len(fs))
	}
	f := fs[0]
	if f.Exchange != "NSE" || f.ExchangeRef == "" || f.Symbol == "" || !strings.HasPrefix(f.ISIN, "INE") || f.URL == "" {
		t.Fatalf("bad filing %+v", f)
	}
	if strings.Contains(f.Subject, "has informed the Exchange") {
		t.Fatalf("subject not shortened: %q", f.Subject)
	}
	if f.PublishedAt.Location().String() != "Asia/Kolkata" {
		t.Fatalf("time zone %v", f.PublishedAt.Location())
	}
}

func TestParseNSEBoardMeetings(t *testing.T) {
	fs, err := ParseNSEBoardMeetings(read(t, "nse_board_meetings.json"), ist)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) == 0 {
		t.Fatal("no rows")
	}
	for _, f := range fs {
		if f.Category != "board_meeting_scheduled" || f.EventDate == nil || !strings.HasPrefix(f.ExchangeRef, "BM:") {
			t.Fatalf("bad %+v", f)
		}
	}
}

func TestParseBSEAnnouncements(t *testing.T) {
	fs, err := ParseBSEAnnouncements(read(t, "bse_announcements.json"), ist)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 2 {
		t.Fatalf("got %d", len(fs))
	}
	if fs[0].Symbol != "500033" || fs[0].Category != "Company Update / Monthly Business Updates" ||
		!strings.HasSuffix(fs[0].URL, ".pdf") || fs[0].PublishedAt.Hour() != 1 {
		t.Fatalf("bad %+v", fs[0])
	}
	if fs[1].URL != "" {
		t.Fatalf("no attachment should give empty url: %q", fs[1].URL)
	}
	ev, _ := ClassifyFiling(fs[1])
	if ev != EvBoardMeeting {
		t.Fatalf("board meeting classified %s", ev)
	}
	// BSE has no ISIN; the company name resolves it.
	d := loadDict(t)
	if id, ok := d.MatchFiling(fs[0]); !ok {
		t.Fatal("Force Motors not matched by name")
	} else if in, _ := d.Info(id); in.Symbol != "FORCEMOT" {
		t.Fatalf("matched %s", in.Symbol)
	}
}

func TestDedupe(t *testing.T) {
	a := "https://economictimes.indiatimes.com/markets/stocks/news/x/articleshow/1.cms?utm_source=rss&from=mdr"
	b := "http://m.economictimes.indiatimes.com/markets/stocks/news/x/articleshow/1.cms/#comments"
	if NormalizeURL(a) != NormalizeURL(b) || URLHash(a) != URLHash(b) {
		t.Fatalf("%s != %s", NormalizeURL(a), NormalizeURL(b))
	}
	if URLHash(a) == URLHash("https://economictimes.indiatimes.com/markets/stocks/news/x/articleshow/2.cms") {
		t.Fatal("different stories hash the same")
	}
	same := TitleSimilarity("BAT exits ITC Hotels with ₹2,367 crore through pre-market block deal",
		"BAT exits ITC Hotels with Rs 2,367 crore via pre-market block deal")
	diff := TitleSimilarity("BAT exits ITC Hotels with ₹2,367 crore through pre-market block deal",
		"Tata Steel Q2 results: net profit jumps 40%")
	if same < SimilarTitleThreshold || diff > 0.3 {
		t.Fatalf("similarity same=%.2f diff=%.2f", same, diff)
	}
}

func TestEventRules(t *testing.T) {
	cases := map[string]string{
		"Tata Steel Q2 results: Net profit jumps 40% YoY":                                                  EvResults,
		"L&T bags order worth Rs 2,500 crore from NHAI":                                                    EvOrderWin,
		"SEBI bars promoters of XYZ from securities market":                                                EvRegulatory,
		"Promoter pledges 5% stake in ABC Ltd":                                                             EvPledge,
		"HDFC Bank Limited Announces Superannuation of Srinivasan Vaidyanathan as Chief Financial Officer": EvMgmtChange,
		"Statutory auditor resigns citing lack of information":                                             EvAuditorChange,
		"Grasim acquires additional stake in Aditya Birla Capital":                                         EvMergerAcq,
		"Board approves 1:5 stock split and 1:1 bonus issue":                                               EvSplit,
		"Bosch declares interim dividend of Rs 170, sets record date":                                      EvDividend,
		"BAT exits ITC Hotels, offloads 6.3% stake":                                                        EvBlockDeal,
		"Fire at company's Gujarat plant halts production":                                                 EvPlantDisrupt,
		"Board meeting intimation to consider Q3 results":                                                  EvBoardMeeting,
		"Sensex ends flat; IT stocks drag":                                                                 EvOther,
	}
	for title, want := range cases {
		if got, _ := Classify(title); got != want {
			t.Errorf("%q → %s, want %s", title, got, want)
		}
	}
	if ev, imp := ClassifyFiling(Filing{Category: "Financial Result Updates", Subject: "Financial results for Q2"}); ev != EvResults || imp != 4 {
		t.Fatalf("results filing %s %d", ev, imp)
	}
	if ev, _ := ClassifyFiling(Filing{Category: "Trading Window-XBRL", Subject: "Trading window closure"}); ev != EvAGM {
		t.Fatalf("routine filing → %s", ev)
	}
}
