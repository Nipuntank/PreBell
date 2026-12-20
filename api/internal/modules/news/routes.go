// Package news is the news module: the feed (news + exchange filings), per-company news, AI impact
// detail, the impact accuracy scorecard, feed health, market-wide news picks, and the jobs that fetch
// and analyse it all.
//
// Routes (under /api, signed in):
//
//	GET /news?filter=holdings|starred|all|filings&symbol=&before=&limit=   feed (newest first, keyset paging)
//	GET /news/instrument/{symbol}?before=&limit=                          news + filings + impacts for one company
//	GET /news/impact/{id}                                                 one impact analysis (+ item, context, check)
//	GET /news/scorecard?days=                                             accuracy by event type / confidence
//	GET /news/sources                                                     feed health (last fetch per source)
//	GET /news/picks?days=7                                                news picks + move since the pick + track record
//
// Jobs (jobs.go): news_fetch, news_google, news_impact, news_brief_events, news_picks.
//
// Files: feed.go (feed, instrument news, impact, scorecard, sources), gist.go (the 2–3 line card gist;
// Clip and Humanize are shared), picks.go, jobs.go. The domain code is in internal/news, internal/impact
// and internal/newspicks.
package news

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "news", API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

// Routes mounts the news endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/news", s.feed)
	r.Get("/news/instrument/{symbol}", s.instrumentNews)
	r.Get("/news/impact/{id}", s.impact)
	r.Get("/news/scorecard", s.scorecard)
	r.Get("/news/sources", s.sources)
	r.Get("/news/picks", s.newsPicks)
}
