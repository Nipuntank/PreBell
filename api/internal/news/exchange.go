package news

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Filing is one exchange announcement before it is stored.
type Filing struct {
	Exchange    string // NSE | BSE
	ExchangeRef string // NSE seq_id / BSE NEWSID — unique per exchange
	Symbol      string // NSE symbol or BSE scrip code
	ISIN        string
	CompanyName string
	Category    string // exchange category ("Financial Result Updates", "Board Meeting Intimation" ...)
	Subject     string
	Body        string
	URL         string // attachment (PDF)
	PublishedAt time.Time
	EventDate   *time.Time // board_meeting_scheduled only
}

// ---- NSE corporate announcements: GET /api/corporate-announcements?index=equities[&from_date&to_date]

type nseAnn struct {
	Symbol   string `json:"symbol"`
	Desc     string `json:"desc"`
	AnDt     string `json:"an_dt"`
	SortDate string `json:"sort_date"`
	Attach   string `json:"attchmntFile"`
	Text     string `json:"attchmntText"`
	SmName   string `json:"sm_name"`
	SmISIN   string `json:"sm_isin"`
	SeqID    string `json:"seq_id"`
	Summary  string `json:"voiceSummary"`
}

// ParseNSEAnnouncements decodes the announcements array. Times are IST.
func ParseNSEAnnouncements(body []byte, loc *time.Location) ([]Filing, error) {
	var rows []nseAnn
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("nse announcements: %w", err)
	}
	out := make([]Filing, 0, len(rows))
	for _, r := range rows {
		if r.SeqID == "" || r.Symbol == "" {
			continue
		}
		t, err := time.ParseInLocation("2006-01-02 15:04:05", r.SortDate, loc)
		if err != nil {
			t, err = time.ParseInLocation("02-Jan-2006 15:04:05", r.AnDt, loc)
			if err != nil {
				continue
			}
		}
		subject := strings.TrimSpace(r.Desc)
		text := CleanText(r.Text)
		body := text
		if s := CleanText(r.Summary); s != "" {
			body = s
		}
		out = append(out, Filing{
			Exchange: "NSE", ExchangeRef: r.SeqID, Symbol: strings.TrimSpace(r.Symbol), ISIN: strings.TrimSpace(r.SmISIN),
			CompanyName: strings.TrimSpace(r.SmName), Category: subject, Subject: nseSubject(subject, text, r.SmName),
			Body: truncate(body, 2000), URL: strings.TrimSpace(r.Attach), PublishedAt: t,
		})
	}
	return out, nil
}

// nseSubject turns "FORCE MOTORS LTD has informed the Exchange regarding Monthly Business Updates..."
// into a short headline; falls back to the category.
func nseSubject(category, text, company string) string {
	s := text
	for _, cut := range []string{"has informed the Exchange regarding ", "has informed the Exchange about ", "has informed the exchange regarding "} {
		if i := strings.Index(s, cut); i >= 0 {
			s = s[i+len(cut):]
			break
		}
	}
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "."))
	if s == "" || len(s) > 300 {
		s = category
	}
	if s == "" {
		s = "Announcement"
	}
	if len(s) > 0 {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return truncate(s, 300)
}

// ---- NSE board meetings: GET /api/corporate-board-meetings?index=equities&from_date&to_date

type nseBM struct {
	Symbol    string `json:"bm_symbol"`
	Date      string `json:"bm_date"`
	Purpose   string `json:"bm_purpose"`
	Desc      string `json:"bm_desc"`
	Timestamp string `json:"bm_timestamp"`
	Name      string `json:"sm_name"`
	ISIN      string `json:"sm_isin"`
	Attach    string `json:"attachment"`
}

// ParseNSEBoardMeetings returns forthcoming board meetings as filings with category
// 'board_meeting_scheduled' and EventDate = meeting date. ExchangeRef = "BM:<symbol>:<date>" so a
// re-run updates rather than duplicates.
func ParseNSEBoardMeetings(body []byte, loc *time.Location) ([]Filing, error) {
	var rows []nseBM
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("nse board meetings: %w", err)
	}
	out := make([]Filing, 0, len(rows))
	for _, r := range rows {
		d, err := time.ParseInLocation("02-Jan-2006", strings.TrimSpace(r.Date), loc)
		if err != nil || r.Symbol == "" {
			continue
		}
		pub, err := time.ParseInLocation("02-Jan-2006 15:04:05", strings.TrimSpace(r.Timestamp), loc)
		if err != nil {
			pub = d
		}
		purpose := strings.TrimSpace(r.Purpose)
		if purpose == "" {
			purpose = "Board Meeting"
		}
		dd := d
		out = append(out, Filing{
			Exchange: "NSE", ExchangeRef: "BM:" + r.Symbol + ":" + d.Format("2006-01-02"), Symbol: r.Symbol, ISIN: r.ISIN,
			CompanyName: r.Name, Category: "board_meeting_scheduled",
			Subject: "Board meeting on " + d.Format("2 Jan 2006") + ": " + purpose, Body: truncate(CleanText(r.Desc), 2000),
			URL: r.Attach, PublishedAt: pub, EventDate: &dd,
		})
	}
	return out, nil
}

// ---- BSE announcements: GET api.bseindia.com/BseIndiaAPI/api/AnnSubCategoryGetData/w?...
// (answers 403 / "{}" to non-browser clients from many networks — see docs/data-sources.md)

type bseResp struct {
	Table []struct {
		NewsID     string `json:"NEWSID"`
		ScripCD    any    `json:"SCRIP_CD"`
		NewsSub    string `json:"NEWSSUB"`
		Headline   string `json:"HEADLINE"`
		NewsDT     string `json:"NEWS_DT"`
		DissemDT   string `json:"DissemDT"`
		Category   string `json:"CATEGORYNAME"`
		SubCat     string `json:"SUBCATNAME"`
		Attachment string `json:"ATTACHMENTNAME"`
		LongName   string `json:"SLONGNAME"`
	} `json:"Table"`
}

// BSEAnnouncementsURL is the JSON behind bseindia.com/corporates/ann for one day (yyyymmdd).
func BSEAnnouncementsURL(day time.Time, page int) string {
	d := day.Format("20060102")
	return fmt.Sprintf("https://api.bseindia.com/BseIndiaAPI/api/AnnSubCategoryGetData/w?pageno=%d&strCat=-1&strPrevDate=%s&strScrip=&strSearch=P&strToDate=%s&strType=C&subcategory=-1", page, d, d)
}

func ParseBSEAnnouncements(body []byte, loc *time.Location) ([]Filing, error) {
	var r bseResp
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("bse announcements: %w", err)
	}
	out := make([]Filing, 0, len(r.Table))
	for _, x := range r.Table {
		if x.NewsID == "" {
			continue
		}
		ts := x.DissemDT
		if ts == "" {
			ts = x.NewsDT
		}
		var t time.Time
		var err error
		for _, l := range []string{"2006-01-02T15:04:05.999", "2006-01-02T15:04:05", "2006-01-02T15:04:05.99", "2006-01-02T15:04:05.9"} {
			if t, err = time.ParseInLocation(l, ts, loc); err == nil {
				break
			}
		}
		if err != nil {
			continue
		}
		code := strings.TrimSpace(fmt.Sprint(x.ScripCD))
		if f, ok := x.ScripCD.(float64); ok {
			code = fmt.Sprintf("%.0f", f)
		}
		u := ""
		if x.Attachment != "" {
			u = "https://www.bseindia.com/xml-data/corpfiling/AttachLive/" + x.Attachment
		}
		cat := strings.TrimSpace(x.Category)
		if x.SubCat != "" {
			cat = strings.TrimSpace(cat + " / " + x.SubCat)
		}
		subj := CleanText(x.NewsSub)
		if subj == "" {
			subj = CleanText(x.Headline)
		}
		out = append(out, Filing{
			Exchange: "BSE", ExchangeRef: x.NewsID, Symbol: code, CompanyName: strings.TrimSpace(x.LongName),
			Category: cat, Subject: truncate(subj, 300), Body: truncate(CleanText(x.Headline), 2000), URL: u, PublishedAt: t,
		})
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
