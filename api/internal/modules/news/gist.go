package news

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"prebell/api/internal/news"
)

const gistMax = 400

// Clip cleans text to plain words and cuts it at a word boundary near gistMax runes.
func Clip(s *string) *string {
	if s == nil {
		return nil
	}
	t := news.CleanText(*s)
	if t == "" {
		return nil
	}
	if utf8.RuneCountInString(t) > gistMax {
		r := []rune(t)[:gistMax]
		cut := len(r)
		for i := len(r) - 1; i > gistMax*3/4; i-- {
			if unicode.IsSpace(r[i]) {
				cut = i
				break
			}
		}
		t = strings.TrimRightFunc(string(r[:cut]), func(c rune) bool { return unicode.IsSpace(c) || unicode.IsPunct(c) }) + "…"
	}
	return &t
}

func sameText(a, b string) bool {
	norm := func(s string) string {
		return strings.ToLower(strings.TrimRightFunc(strings.TrimSpace(news.CleanText(s)), unicode.IsPunct))
	}
	return norm(a) == norm(b)
}

// Humanize turns a category code like "board_meeting_scheduled" into "Board meeting scheduled".
func Humanize(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", " "))
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// gistOf picks the best stored summary for one card. Returns (nil, "") when nothing adds to the title.
func gistOf(it *feedItem) (*string, string) {
	for _, c := range it.Impacts {
		if g := Clip(c.Summary); g != nil {
			return g, "ai"
		}
	}
	if g := Clip(it.Summary); g != nil && !sameText(*g, it.Title) {
		return g, "ai"
	}
	if g := Clip(it.detail); g != nil && !sameText(*g, it.Title) {
		if it.Kind == "filing" {
			return g, "filing"
		}
		return g, "feed"
	}
	if it.Kind == "filing" && it.Category != nil && *it.Category != "" {
		cat := Humanize(*it.Category)
		if !sameText(cat, it.Title) {
			g := cat + ": " + it.Title
			return Clip(&g), "filing"
		}
	}
	return nil, ""
}
