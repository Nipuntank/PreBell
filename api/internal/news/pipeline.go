package news

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
)

// AmbiguityResolver picks companies for a headline whose only clue is a group word ("Tata group").
// The impact package provides an AI implementation; nil = skip (no AI key).
type AmbiguityResolver func(ctx context.Context, title string, candidates []Instrument) ([]int64, error)

// Pipeline fetches every source once and stores what is new. It never calls AI except through
// Resolve (optional).
type Pipeline struct {
	Store   *Store
	F       *Fetcher
	NSE     *NSEClient
	Loc     *time.Location
	Feeds   []Feed
	Resolve AmbiguityResolver
	dict    *Dictionary
}

// SourceStats is reported in job_run.detail per source.
type SourceStats struct {
	Fetched int    `json:"fetched"`
	New     int    `json:"new"`
	Dup     int    `json:"dup"`
	Matched int    `json:"matched"` // new or existing items that got ≥ 1 company link this run
	Status  string `json:"status"`
}

func NewPipeline(store *Store, loc *time.Location) *Pipeline {
	f := NewFetcher()
	return &Pipeline{Store: store, F: f, NSE: &NSEClient{F: f}, Loc: loc, Feeds: Feeds}
}

func (p *Pipeline) Dict(ctx context.Context) (*Dictionary, error) {
	if p.dict != nil {
		return p.dict, nil
	}
	ins, err := p.Store.LoadInstruments(ctx)
	if err != nil {
		return nil, err
	}
	p.dict = NewDictionary(ins)
	return p.dict, nil
}

// RunFeeds reads every RSS feed (conditional GET) and stores new items.
func (p *Pipeline) RunFeeds(ctx context.Context) (map[string]*SourceStats, error) {
	d, err := p.Dict(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]*SourceStats{}
	for _, f := range p.Feeds {
		st := &SourceStats{}
		out[f.Key] = st
		state, err := p.Store.GetState(ctx, f.Key)
		if err != nil {
			return out, err
		}
		resp, err := p.F.Get(ctx, f.URL, state.ETag, state.LastModified, nil)
		if err != nil {
			st.Status = err.Error()
			_ = p.Store.PutState(ctx, f.Key, st.Status, "", "", 0)
			slog.Warn("news feed failed", "feed", f.Key, "err", err)
			continue
		}
		if resp.NotModified {
			st.Status = "not_modified"
			_ = p.Store.PutState(ctx, f.Key, st.Status, "", "", 0)
			continue
		}
		items, err := ParseFeed(resp.Body, f.Source, p.Loc)
		if err != nil {
			st.Status = "parse: " + err.Error()
			_ = p.Store.PutState(ctx, f.Key, st.Status, "", "", 0)
			continue
		}
		st.Fetched = len(items)
		for _, it := range items {
			if err := p.storeItem(ctx, d, it, nil, st); err != nil {
				return out, err
			}
		}
		st.Status = "ok"
		_ = p.Store.PutState(ctx, f.Key, "ok", resp.ETag, resp.LastModified, len(items))
		time.Sleep(300 * time.Millisecond)
	}
	return out, nil
}

// storeItem classifies, de-duplicates, stores and links one item. only (Google News) limits links
// to the queried company.
func (p *Pipeline) storeItem(ctx context.Context, d *Dictionary, it Item, only *WatchedInstrument, st *SourceStats) error {
	if it.PublishedAt.Before(time.Now().Add(-7 * 24 * time.Hour)) {
		return nil // old items re-appearing in a feed
	}
	if junkTitle.MatchString(it.Title) {
		return nil // quote / price-history pages, not news
	}
	ev, imp := Classify(it.Title + " " + it.Description)
	matches, amb := d.Match(it.Title)
	if len(matches) == 0 && only == nil && it.Description != "" {
		// Fall back to the first sentence of the description, official names only (no symbols).
		first := it.Description
		if i := strings.IndexAny(first, ".!?"); i > 0 {
			first = first[:i]
		}
		ms, _ := d.Match(first)
		for _, m := range ms {
			if strings.Contains(m.Phrase, " ") { // multi-word names only: fewer false positives
				matches = append(matches, m)
			}
		}
	}
	if only != nil {
		if skipPublishers[strings.ToLower(it.Publisher)] {
			return nil
		}
		var keep []Match
		for _, m := range matches {
			if m.InstrumentID == only.ID {
				keep = append(keep, m)
			}
		}
		if len(keep) == 0 && len(matches) == 0 && mentions(it.Title, only) {
			keep = append(keep, Match{InstrumentID: only.ID, Symbol: only.Symbol})
		}
		if len(keep) == 0 {
			return nil // Google returned a story that doesn't name the company in its headline
		}
		matches = keep
	}
	ids := make([]int64, 0, len(matches))
	for _, m := range matches {
		ids = append(ids, m.InstrumentID)
	}
	id, isNew, err := p.Store.InsertNews(ctx, it, ev, imp, ids)
	if err != nil {
		return fmt.Errorf("insert news: %w", err)
	}
	if isNew {
		st.New++
	} else {
		st.Dup++
	}
	method := "dictionary"
	if len(matches) == 0 && len(amb) > 0 && p.Resolve != nil && isNew {
		var cands []Instrument
		for _, a := range amb {
			for _, cid := range a.Candidates {
				if in, ok := d.Info(cid); ok {
					cands = append(cands, in)
				}
			}
		}
		ids, err := p.Resolve(ctx, it.Title, cands)
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Info("ambiguous match skipped", "title", it.Title, "err", err)
		}
		for _, cid := range ids {
			matches = append(matches, Match{InstrumentID: cid})
		}
		method = "ai"
	}
	for _, m := range matches {
		if err := p.Store.LinkCompany(ctx, id, m.InstrumentID, method); err != nil {
			return err
		}
	}
	if len(matches) > 0 {
		st.Matched++
	}
	return nil
}

// junkTitle: auto-generated quote pages that feeds and Google News carry ("HDFC Bank Share Price
// Highlights: ...", "HDFC BANK LTD Equity Price and Quote").
var junkTitle = regexp.MustCompile(`(?i)(share|stock|equity) price (highlights|live updates|history|and quote|today)|price and quote|stock price live|share price live|\bstock price prediction\b|share price prediction|share price target 20`)

// skipPublishers: Google News sometimes returns social-media posts; they are not news.
var skipPublishers = map[string]bool{"facebook": true, "youtube": true, "instagram": true, "x": true, "twitter": true,
	"linkedin": true, "x.com": true, "threads": true, "reddit": true}

// mentions: the headline names the company by a looser test (its first distinctive word), used only
// when we already know which company the Google News query was about.
func mentions(title string, w *WatchedInstrument) bool {
	t := " " + NormTitle(title) + " "
	if w.Symbol != "" && strings.Contains(title, w.Symbol) && len(w.Symbol) >= 3 {
		return true
	}
	core, _ := variants(w.Name)
	words := strings.Fields(core)
	if len(words) == 0 {
		return false
	}
	if strings.Contains(t, " "+NormTitle(core)+" ") {
		return true
	}
	first := words[0]
	return len(first) >= 4 && !commonWords[first] && !groupWords[first] && strings.Contains(t, " "+first+" ")
}

// RunNSE stores NSE corporate announcements. It first reads the latest 20 (small response); only if
// all 20 are new does it fetch today's full list.
func (p *Pipeline) RunNSE(ctx context.Context) (*SourceStats, error) {
	st := &SourceStats{}
	d, err := p.Dict(ctx)
	if err != nil {
		return st, err
	}
	body, err := p.NSE.API(ctx, "/api/corporate-announcements?index=equities", "/companies-listing/corporate-filings-announcements")
	if err != nil {
		st.Status = err.Error()
		_ = p.Store.PutState(ctx, "nse_announcements", st.Status, "", "", 0)
		return st, nil
	}
	fs, err := ParseNSEAnnouncements(body, p.Loc)
	if err != nil {
		st.Status = err.Error()
		return st, nil
	}
	allNew := len(fs) > 0
	for _, f := range fs {
		ok, err := p.Store.FilingExists(ctx, "NSE", f.ExchangeRef)
		if err != nil {
			return st, err
		}
		if ok {
			allNew = false
			break
		}
	}
	if allNew {
		// More than 20 filings since the last run (or the first run): read yesterday + today in full.
		now := time.Now().In(p.Loc)
		from, to := now.AddDate(0, 0, -1).Format("02-01-2006"), now.Format("02-01-2006")
		time.Sleep(time.Second)
		if b2, err := p.NSE.API(ctx, "/api/corporate-announcements?index=equities&from_date="+from+"&to_date="+to,
			"/companies-listing/corporate-filings-announcements"); err == nil {
			if more, err := ParseNSEAnnouncements(b2, p.Loc); err == nil {
				seen := map[string]bool{}
				for _, f := range fs {
					seen[f.ExchangeRef] = true
				}
				for _, f := range more {
					if !seen[f.ExchangeRef] {
						fs = append(fs, f)
					}
				}
			}
		}
	}
	st.Fetched = len(fs)
	for _, f := range fs {
		if err := p.storeFiling(ctx, d, f, st); err != nil {
			return st, err
		}
	}
	st.Status = "ok"
	_ = p.Store.PutState(ctx, "nse_announcements", "ok", "", "", len(fs))
	return st, nil
}

// RunBSE stores BSE announcements for today (page 1). BSE often refuses non-browser clients
// (Akamai 403 or an empty "{}"); that is recorded as the status and not treated as a job failure.
func (p *Pipeline) RunBSE(ctx context.Context) (*SourceStats, error) {
	st := &SourceStats{}
	d, err := p.Dict(ctx)
	if err != nil {
		return st, err
	}
	resp, err := p.F.Get(ctx, BSEAnnouncementsURL(time.Now().In(p.Loc), 1), "", "", map[string]string{
		"Accept": "application/json, text/plain, */*", "Referer": "https://www.bseindia.com/", "Origin": "https://www.bseindia.com",
	})
	if err != nil {
		st.Status = err.Error()
		_ = p.Store.PutState(ctx, "bse_announcements", st.Status, "", "", 0)
		return st, nil
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(resp.Body, &probe) == nil && len(probe) == 0 {
		st.Status = "empty_response"
		_ = p.Store.PutState(ctx, "bse_announcements", st.Status, "", "", 0)
		return st, nil
	}
	fs, err := ParseBSEAnnouncements(resp.Body, p.Loc)
	if err != nil {
		st.Status = err.Error()
		return st, nil
	}
	st.Fetched = len(fs)
	for _, f := range fs {
		if err := p.storeFiling(ctx, d, f, st); err != nil {
			return st, err
		}
	}
	st.Status = "ok"
	_ = p.Store.PutState(ctx, "bse_announcements", "ok", "", "", len(fs))
	return st, nil
}

func (p *Pipeline) storeFiling(ctx context.Context, d *Dictionary, f Filing, st *SourceStats) error {
	var iid *int64
	if id, ok := d.MatchFiling(f); ok {
		iid = &id
	}
	ev, imp := ClassifyFiling(f)
	_, isNew, err := p.Store.UpsertFiling(ctx, f, iid, ev, imp)
	if err != nil {
		return fmt.Errorf("upsert filing %s/%s: %w", f.Exchange, f.ExchangeRef, err)
	}
	if isNew {
		st.New++
		if iid != nil {
			st.Matched++
		}
	} else {
		st.Dup++
	}
	return nil
}

// RunGoogleNews queries Google News for up to `limit` held/starred companies not searched in the
// last minAge (default pacing: 10 companies per 15-minute run, each at most every 45 minutes).
func (p *Pipeline) RunGoogleNews(ctx context.Context, limit int, minAge time.Duration) (*SourceStats, error) {
	st := &SourceStats{}
	d, err := p.Dict(ctx)
	if err != nil {
		return st, err
	}
	ws, err := p.Store.WatchedInstruments(ctx, limit, minAge)
	if err != nil {
		return st, err
	}
	for i := range ws {
		w := ws[i]
		core, _ := variants(w.Name)
		q := `"` + core + `" share OR stock when:2d`
		key := fmt.Sprintf("gnews:%d", w.ID)
		resp, err := p.F.Get(ctx, GoogleNewsURL(q), "", "", nil)
		if err != nil {
			_ = p.Store.PutState(ctx, key, err.Error(), "", "", 0)
			st.Status = err.Error()
			continue
		}
		items, err := ParseFeed(resp.Body, "google_news", p.Loc)
		if err != nil {
			_ = p.Store.PutState(ctx, key, "parse: "+err.Error(), "", "", 0)
			continue
		}
		if len(items) > 25 {
			items = items[:25]
		}
		st.Fetched += len(items)
		for _, it := range items {
			if err := p.storeItem(ctx, d, it, &w, st); err != nil {
				return st, err
			}
		}
		_ = p.Store.PutState(ctx, key, "ok", "", "", len(items))
		time.Sleep(700 * time.Millisecond)
	}
	if st.Status == "" {
		st.Status = fmt.Sprintf("ok (%d companies)", len(ws))
	}
	return st, nil
}
