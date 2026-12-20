package telegram

import (
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Telegram HTML tags we emit; a cut message must close the ones still open.
var tagTokRe = regexp.MustCompile(`<(/?)([a-zA-Z-]+)[^>]*>`)

// openTags returns the tags still open at the end of s (outermost first), as their full opening text.
func openTags(s string) []string {
	var stack []string
	for _, m := range tagTokRe.FindAllStringSubmatch(s, -1) {
		name := strings.ToLower(m[2])
		if m[1] == "" {
			if name == "br" {
				continue
			}
			stack = append(stack, m[0])
			continue
		}
		for i := len(stack) - 1; i >= 0; i-- { // pop to the matching opener
			if tagName(stack[i]) == name {
				stack = stack[:i]
				break
			}
		}
	}
	return stack
}

func tagName(open string) string {
	m := tagTokRe.FindStringSubmatch(open)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[2])
}

// closeTags: "</b></blockquote>" for open tags [<blockquote …>, <b>].
func closeTags(open []string) string {
	var b strings.Builder
	for i := len(open) - 1; i >= 0; i-- {
		b.WriteString("</" + tagName(open[i]) + ">")
	}
	return b.String()
}

// safeCut moves a byte cut point back so it is not inside a tag ("<…>") or an entity ("&amp;").
func safeCut(s string, at int) int {
	if lt := strings.LastIndex(s[:at], "<"); lt >= 0 && !strings.Contains(s[lt:at], ">") {
		at = lt
	}
	if amp := strings.LastIndex(s[:at], "&"); amp >= 0 && !strings.Contains(s[amp:at], ";") && at-amp <= 10 {
		at = amp
	}
	return at
}

// prefixWithin: byte index of the longest prefix of s within limit UTF-16 units.
func prefixWithin(s string, limit int) int {
	cut, units := 0, 0
	for i, r := range s {
		w := len(utf16.Encode([]rune{r}))
		if units+w > limit {
			break
		}
		units += w
		cut = i + utf8.RuneLen(r)
	}
	return cut
}

// FitHTML shortens Telegram HTML to at most limit UTF-16 units: cut at a line / word boundary (never
// inside a tag or an entity), add "…" and close every tag left open. Text within the limit is unchanged.
func FitHTML(s string, limit int) string {
	if limit <= 0 {
		limit = MaxMessageLen
	}
	if u16len(s) <= limit {
		return s
	}
	budget := limit - 1 // the ellipsis
	for budget > 0 {
		at := prefixWithin(s, budget)
		head := s[:at]
		for _, sep := range []string{"\n", " "} {
			if i := strings.LastIndex(head, sep); i > len(head)*2/3 {
				at = i
				break
			}
		}
		at = safeCut(s, at)
		out := strings.TrimRight(s[:at], " \n") + "…"
		out += closeTags(openTags(out))
		if u16len(out) <= limit {
			return out
		}
		budget -= u16len(out) - limit + 8 // room for the closing tags, try again
	}
	return "…"
}
