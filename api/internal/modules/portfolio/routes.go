// Package portfolio is the portfolio module: accounts, holdings (quick entry or dated transactions),
// transactions, mutual funds + SIPs, other assets, file imports (CAS PDF, broker CSV) and broker
// connections (Angel One, read-only). Every handler scopes by the signed-in user; a row belonging to
// another user is indistinguishable from a missing row (404).
//
// Routes (under /api/portfolio, signed in):
//
//	GET /overview, GET /lookup
//	GET|POST /accounts, PUT|DELETE /accounts/{id}
//	GET /holdings, POST /holdings/quick, GET|PUT|DELETE /holdings/{id}, POST /holdings/{id}/add-buy-dates
//	GET|POST /txns, PUT|DELETE /txns/{id}
//	GET /mf, POST /mf/sip
//	GET|POST /assets, PUT|DELETE /assets/{id}
//	GET|POST /imports, GET /imports/{id}, POST /imports/{id}/commit, POST /imports/{id}/cancel   (imports.go)
//	GET /brokers, POST /brokers/{broker}/connect|callback|sync, DELETE /brokers/{broker}         (broker.go)
//
// Jobs (jobs.go): portfolio_corporate_actions. Files: portfolio.go (accounts, holdings, txns, MF, assets,
// overview), convert.go (quick entry → dated buys), imports.go, broker.go. Domain code: internal/portfolio,
// internal/portfoliodb, internal/broker, internal/importrun. Queries: portfolio.sql.
package portfolio

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "portfolio", API: Routes, Jobs: Jobs})
}

type handlers struct{ *modules.Deps }

// Routes mounts the portfolio endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	env = newEnv()
	r.Route("/portfolio", func(r chi.Router) {
		r.Get("/overview", s.overview)
		r.Get("/lookup", s.lookup)

		r.Get("/accounts", s.listAccounts)
		r.Post("/accounts", s.createAccount)
		r.Put("/accounts/{id}", s.updateAccount)
		r.Delete("/accounts/{id}", s.deleteAccount)

		r.Get("/holdings", s.listHoldings)
		r.Post("/holdings/quick", s.quickEntry)
		r.Get("/holdings/{id}", s.holdingDetail)
		r.Put("/holdings/{id}", s.updateHolding)
		r.Delete("/holdings/{id}", s.deleteHolding)
		r.Post("/holdings/{id}/add-buy-dates", s.convertHolding) // quick entry → dated buys

		r.Get("/txns", s.listTxns)
		r.Post("/txns", s.createTxn)
		r.Put("/txns/{id}", s.updateTxn)
		r.Delete("/txns/{id}", s.deleteTxn)

		r.Get("/mf", s.listMF)
		r.Post("/mf/sip", s.sip)

		r.Get("/assets", s.listAssets)
		r.Post("/assets", s.createAsset)
		r.Put("/assets/{id}", s.updateAsset)
		r.Delete("/assets/{id}", s.deleteAsset)

		r.Get("/imports", s.listImports)
		r.Post("/imports", s.upload)
		r.Get("/imports/{id}", s.getImport)
		r.Post("/imports/{id}/commit", s.commitImport)
		r.Post("/imports/{id}/cancel", s.cancelImport)

		r.Get("/brokers", s.listBrokers)
		r.Post("/brokers/{broker}/connect", s.brokerConnect)
		r.Post("/brokers/{broker}/callback", s.brokerCallback)
		r.Post("/brokers/{broker}/sync", s.brokerSync)
		r.Delete("/brokers/{broker}", s.brokerDisconnect)
	})
}
