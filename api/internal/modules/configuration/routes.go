// Package configuration is the Configuration page's API: the state of every integration (Telegram bot
// and webhook, AI provider, Angel One live prices, email) in one call, plus the runtime AI provider switch.
//
// Routes (under /api, signed in):
//
//	GET /configuration              status of each integration (?refresh=1 re-runs the live Telegram checks)
//	PUT /configuration/ai-provider  {provider: "gemini" | "claude" | "auto"} — server-wide; "auto" = follow api/.env
//
// Secrets never leave the server: the response only says whether each env var is set. The provider
// choice is stored in the existing analytics_config table (key 'ai_provider'; no table of its own) and
// applied with llm.SetProviderOverride, so the next AI call uses it without a restart. Who may switch:
// CONFIG_ADMIN_EMAILS (empty = any signed-in user). The Telegram connect flow itself stays on the
// telegram module's endpoints (/telegram/link-code, /telegram/link, /telegram/status); channel on/off
// on PUT /notifications/settings. No jobs.
package configuration

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "configuration", API: Routes})
}

type handlers struct{ *modules.Deps }

// Routes mounts the configuration endpoints under /api and loads the saved AI provider choice.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	startProviderSync(d)
	r.Get("/configuration", s.get)
	r.Put("/configuration/ai-provider", s.putProvider)
}
