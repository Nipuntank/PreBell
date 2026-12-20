// Package audit is the Activity log module.
//
// Routes (under /api, signed in):
//
//	GET /audit?entity=&action=&from=&to=&q=&limit=50&before=<cursor>
//	    → {items: [{id, at, entity, entityId, action, source, summary, changes, txId}], nextCursor}
//
// Only the caller's rows. Rows are written by Postgres triggers (migration 20261204007200_audit_log.sql), so
// this module only reads. Filter parsing and cursor paging live in internal/audit. No jobs. Queries: audit.sql.
// Files: routes.go, list.go.
package audit

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "audit", API: Routes})
}

type handlers struct{ *modules.Deps }

// Routes mounts the Activity log endpoint under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/audit", s.list)
}
