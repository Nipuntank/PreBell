// Package telegram is the Telegram module: the bot's webhook and the website side of linking a chat.
//
// Routes:
//
//	POST /telegram/webhook         public (outside /api); the bot checks Telegram's secret-token header
//	GET  /api/telegram/status      link state (+ whether the bot / webhook are configured)
//	POST /api/telegram/link-code   one-time code for "/start <code>" (+ deep link)
//	DELETE /api/telegram/link      unlink the chat
//
// Bot and LinkStatus are shared with the settings module (test message, settings page). No jobs: alerts
// and briefs are sent by the alerts and briefs modules. The bot itself is internal/telegram/bot;
// docs/telegram.md has the setup.
package telegram

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "telegram", Public: PublicRoutes, API: Routes})
}

type handlers struct{ *modules.Deps }

// PublicRoutes mounts the webhook at the root (it guards itself with the webhook secret).
func PublicRoutes(r chi.Router, d *modules.Deps) {
	r.Post("/telegram/webhook", func(w http.ResponseWriter, req *http.Request) { Bot(d).ServeHTTP(w, req) })
}

// Routes mounts the link endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/telegram/status", s.telegramStatus)
	r.Post("/telegram/link-code", s.linkCode)
	r.Delete("/telegram/link", s.unlink)
}
