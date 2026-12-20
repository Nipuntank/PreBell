// Package all links every feature module into the binary; each one registers itself in init().
// Add a line here when you add a module.
package all

import (
	_ "prebell/api/internal/modules/alerts"
	_ "prebell/api/internal/modules/analysis"
	_ "prebell/api/internal/modules/audit"
	_ "prebell/api/internal/modules/auth"
	_ "prebell/api/internal/modules/briefs"
	_ "prebell/api/internal/modules/chat"
	_ "prebell/api/internal/modules/configuration"
	_ "prebell/api/internal/modules/cron"
	_ "prebell/api/internal/modules/holidays"
	_ "prebell/api/internal/modules/market"
	_ "prebell/api/internal/modules/metals"
	_ "prebell/api/internal/modules/mutualfunds"
	_ "prebell/api/internal/modules/news"
	_ "prebell/api/internal/modules/portfolio"
	_ "prebell/api/internal/modules/premarket"
	_ "prebell/api/internal/modules/reports"
	_ "prebell/api/internal/modules/review"
	_ "prebell/api/internal/modules/settings"
	_ "prebell/api/internal/modules/signals"
	_ "prebell/api/internal/modules/telegram"
)
