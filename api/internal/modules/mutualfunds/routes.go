// Package mutualfunds is the mutual fund page module. The user's MF holdings and SIPs are portfolio
// routes (/portfolio/mf, /portfolio/mf/sip).
//
// Routes (under /api, signed in):
//
//	GET /funds/{code}            scheme detail, 1-year NAV stats (when NAVs are tracked), the caller's star
//	GET /funds/{code}/navs?range= NAV history (kept for starred or held funds)
//	GET /funds/{code}/holdings   latest monthly portfolio disclosure: positions, sector and asset-type totals
//
// No jobs (NAVs and disclosures come from the Python amfi jobs). Queries: market.sql (GetMfScheme, MfNavHistory).
package mutualfunds

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "mutualfunds", API: Routes})
}

type handlers struct{ *modules.Deps }

// Routes mounts the fund endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/funds/{code}", s.fund)
	r.Get("/funds/{code}/navs", s.fundNavs)
	r.Get("/funds/{code}/holdings", s.fundHoldings)
}
