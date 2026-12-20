// Package briefs is the briefs module: the morning brief and the evening wrap, sent to Telegram on
// trading days. It has no HTTP routes (brief settings are part of GET/PUT /api/notifications/settings);
// the content is built by internal/briefs from brief_item rows other modules add (news, signals,
// analysis notices, the weekly report).
//
// Jobs (jobs.go): brief_morning (08:30), brief_evening (16:00).
package briefs

import "prebell/api/internal/modules"

func init() {
	modules.Register(modules.Module{Name: "briefs", Jobs: Jobs})
}
