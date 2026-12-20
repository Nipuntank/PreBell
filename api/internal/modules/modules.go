// Package modules is the registry the server is assembled from. Each feature module lives in
// internal/modules/<name>/ and registers itself from its routes.go init():
//
//	func init() { modules.Register(modules.Module{Name: "news", API: Routes, Jobs: Jobs}) }
//
// internal/modules/all imports every module for that side effect; the server (internal/httpapi)
// mounts the routes and cmd/server registers the jobs. See README.md in this folder.
package modules

import (
	"fmt"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/auth"
	"prebell/api/internal/config"
	"prebell/api/internal/cron"
	"prebell/api/internal/db"
	"prebell/api/internal/market"
)

// Deps is what a module's routes and jobs get. Handlers usually embed it:
//
//	type handlers struct{ *modules.Deps }
type Deps struct {
	Cfg  *config.Config
	Pool *pgxpool.Pool
	Q    *db.Queries
	Auth *auth.Service    // own auth (docs/auth.md); Auth.Middleware guards /api
	Cron *cron.Dispatcher // the /cron/tick dispatcher (set before routes are mounted)
	Cal  *market.Calendar // NSE trading calendar shared by the job schedules
}

// Now is the current time in the app timezone (IST).
func (d *Deps) Now() time.Time { return time.Now().In(d.Cfg.Location) }

// Module is one feature module. Every field but Name is optional.
type Module struct {
	Name string
	// Public mounts routes at the root, outside the /api auth group. Each one must guard itself
	// (cron secret, webhook secret, or the auth endpoints themselves).
	Public func(r chi.Router, d *Deps)
	// API mounts routes under /api, behind auth.Middleware.
	API func(r chi.Router, d *Deps)
	// Jobs returns the module's /cron/tick jobs. Every job name must be listed in TickOrder.
	Jobs func(d *Deps) []cron.Job
}

var registry []Module

// Register adds a module. Call it from the module's init().
func Register(m Module) {
	for _, x := range registry {
		if x.Name == m.Name {
			panic("modules: duplicate module " + m.Name)
		}
	}
	registry = append(registry, m)
}

// All returns the registered modules (registration order).
func All() []Module { return append([]Module(nil), registry...) }

// MountPublic mounts every module's Public routes on the root router.
func MountPublic(r chi.Router, d *Deps) {
	for _, m := range registry {
		if m.Public != nil {
			m.Public(r, d)
		}
	}
}

// MountAPI mounts every module's API routes on the /api router.
func MountAPI(r chi.Router, d *Deps) {
	for _, m := range registry {
		if m.API != nil {
			m.API(r, d)
		}
	}
}

// Jobs collects every module's jobs and returns them in TickOrder. It panics on a job that is not
// listed in TickOrder, on a duplicate name, and on a TickOrder entry no module provides, so a new
// job cannot be added without deciding where it runs in the tick.
func Jobs(d *Deps) []cron.Job {
	byName := map[string]cron.Job{}
	for _, m := range registry {
		if m.Jobs == nil {
			continue
		}
		for _, j := range m.Jobs(d) {
			if _, dup := byName[j.Name]; dup {
				panic("modules: duplicate job " + j.Name)
			}
			byName[j.Name] = j
		}
	}
	out := make([]cron.Job, 0, len(byName))
	for _, name := range TickOrder {
		j, ok := byName[name]
		if !ok {
			panic(fmt.Sprintf("modules: TickOrder lists %q but no module provides it", name))
		}
		out = append(out, j)
		delete(byName, name)
	}
	for name := range byName {
		panic(fmt.Sprintf("modules: job %q is not listed in modules.TickOrder", name))
	}
	return out
}
