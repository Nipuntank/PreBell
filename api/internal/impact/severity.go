package impact

import "prebell/api/internal/news"

var sevRank = map[string]int{"digest": 0, "normal": 1, "critical": 2}

func maxSev(a, b string) string {
	if sevRank[b] > sevRank[a] {
		return b
	}
	return a
}

func minSev(a, b string) string {
	if sevRank[b] < sevRank[a] {
		return b
	}
	return a
}

// Severity applies §19 + §11.4 for one user's relation to the company.
//
//   - eventType: the classified event; its base severity comes from news.Events.
//   - size: the AI impact size ("" when there is no AI analysis).
//   - holder: the user holds it (false = starred only).
//   - filing: the item is an exchange filing (authoritative); news articles without an AI analysis are
//     capped at "normal" so an article never outranks the filing it reports on.
//
// Holder: max(event default, size rule: large→critical, medium→normal, small→digest).
// Starred only: the holder result capped at normal (§19 "news impact on starred: large/medium = normal").
// Dividend/bonus/split stay digest unless the AI calls the impact medium or large.
func Severity(eventType, size string, holder, filing bool) string {
	base := news.Events[eventType].Severity
	if base == "" {
		base = "digest"
	}
	sev := base
	switch size {
	case "large":
		sev = maxSev(base, "critical")
	case "medium":
		sev = maxSev(base, "normal")
	case "small":
		// small impact: keep the event default for critical event types (results filed, auditor exit…),
		// otherwise digest.
		if base != "critical" {
			sev = "digest"
		}
	case "":
		if !filing {
			sev = minSev(base, "normal")
		}
	}
	if !holder {
		sev = minSev(sev, "normal")
	}
	return sev
}
