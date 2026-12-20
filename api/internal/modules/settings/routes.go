// Package settings is the notification settings module (the Settings page's delivery, thresholds and
// AI preferences; the Telegram connect card uses the telegram module).
//
// Routes (under /api, signed in):
//
//	GET  /notifications/settings   channel (quiet hours, daily cap, briefs, routing), thresholds, enabled kinds, Telegram link
//	PUT  /notifications/settings   partial update of the same
//	POST /notifications/mute       {minutes}; 0 = unmute
//	POST /notifications/test       send a test message to the linked chat
//	GET  /notifications/ai-prefs   {premarket, newsPicks} Telegram delivery (default on)
//	PUT  /notifications/ai-prefs
//
// No jobs. Queries: alerts.sql (channel, rules), premarket.sql (GetPrefs, SetPrefs).
package settings

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "settings", API: Routes})
}

type handlers struct{ *modules.Deps }

// Routes mounts the settings endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/notifications/settings", s.getSettings)
	r.Put("/notifications/settings", s.putSettings)
	r.Post("/notifications/mute", s.mute)
	r.Post("/notifications/test", s.test)
	r.Get("/notifications/ai-prefs", s.getPrefs)
	r.Put("/notifications/ai-prefs", s.putPrefs)
}
