package agent

import (
	"html"
	"regexp"
	"strings"
)

var (
	reBold   = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	reItalic = regexp.MustCompile(`(^|[^*\w])_([^_\n]+)_([^\w]|$)`)
	reCode   = regexp.MustCompile("`([^`\n]+)`")
	reLink   = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)
	reHead   = regexp.MustCompile(`^#{1,6}\s+(.*)$`)
	reBullet = regexp.MustCompile(`^\s*[-*]\s+`)
	reTblSep = regexp.MustCompile(`^\|?\s*:?-{2,}`)
)

// TelegramHTML converts the agent's Markdown to Telegram's HTML subset (b, i, code, a) and appends
// sources not already linked. Everything else is escaped.
func TelegramHTML(md string, sources []Source) string {
	lines := strings.Split(md, "\n")
	var out []string
	inFence := false
	for _, ln := range lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "```") {
			if inFence {
				out = append(out, "</pre>")
			} else {
				out = append(out, "<pre>")
			}
			inFence = !inFence
			continue
		}
		if inFence {
			out = append(out, html.EscapeString(ln))
			continue
		}
		if reTblSep.MatchString(strings.TrimSpace(ln)) && strings.Contains(ln, "-") && strings.Count(ln, "|") >= 1 {
			continue // markdown table separator row
		}
		if m := reHead.FindStringSubmatch(ln); m != nil {
			out = append(out, "<b>"+inline(m[1])+"</b>")
			continue
		}
		if reBullet.MatchString(ln) {
			ln = "• " + reBullet.ReplaceAllString(ln, "")
		}
		if t := strings.TrimSpace(ln); strings.HasPrefix(t, "|") && strings.HasSuffix(t, "|") {
			cells := strings.Split(strings.Trim(t, "|"), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			ln = strings.Join(cells, " · ")
		}
		out = append(out, inline(ln))
	}
	if inFence {
		out = append(out, "</pre>")
	}
	s := strings.TrimSpace(strings.Join(out, "\n"))
	var extra []string
	for _, src := range sources {
		if !strings.Contains(md, src.URL) {
			title := src.Title
			if title == "" {
				title = src.URL
			}
			extra = append(extra, `• <a href="`+html.EscapeString(src.URL)+`">`+html.EscapeString(title)+`</a>`)
		}
	}
	if len(extra) > 0 {
		s += "\n\n<b>Sources</b>\n" + strings.Join(extra, "\n")
	}
	return s
}

func inline(s string) string {
	// pull links out before escaping
	type link struct{ text, url string }
	var links []link
	s = reLink.ReplaceAllStringFunc(s, func(m string) string {
		p := reLink.FindStringSubmatch(m)
		links = append(links, link{p[1], p[2]})
		return "\x00" + string(rune('A'+len(links)-1)) + "\x00"
	})
	s = html.EscapeString(s)
	s = reCode.ReplaceAllString(s, "<code>$1</code>")
	s = reBold.ReplaceAllString(s, "<b>$1</b>")
	s = reItalic.ReplaceAllString(s, "$1<i>$2</i>$3")
	for i, l := range links {
		s = strings.Replace(s, "\x00"+string(rune('A'+i))+"\x00",
			`<a href="`+html.EscapeString(l.url)+`">`+html.EscapeString(l.text)+`</a>`, 1)
	}
	return s
}
