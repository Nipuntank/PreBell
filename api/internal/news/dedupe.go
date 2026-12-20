package news

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strings"
	"unicode"
)

// NormalizeURL drops tracking parameters and fragments, lower-cases scheme + host and trims a
// trailing slash, so the same story shared with different utm tags hashes the same.
func NormalizeURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.TrimSpace(raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
	u.Host = strings.TrimPrefix(strings.ToLower(u.Host), "m.")
	u.Fragment = ""
	q := u.Query()
	for k := range q {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "utm_") || lk == "from" || lk == "ref" || lk == "fbclid" || lk == "gclid" || lk == "src" {
			q.Del(k)
		}
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		for j, v := range q[k] {
			if i+j > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(k) + "=" + url.QueryEscape(v))
		}
	}
	u.RawQuery = b.String()
	s := u.String()
	return strings.TrimSuffix(s, "/")
}

// URLHash is the news_item.url_hash value (sha256 of the normalized URL, hex).
func URLHash(raw string) string {
	h := sha256.Sum256([]byte(NormalizeURL(raw)))
	return hex.EncodeToString(h[:16])
}

// NormTitle lower-cases, drops punctuation and collapses spaces — used for exact-title dedupe and
// for the Go-side similarity check in tests (the DB uses pg_trgm similarity()).
func NormTitle(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '%' {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// TitleSimilarity is a trigram Jaccard similarity like pg_trgm's similarity() (0..1).
func TitleSimilarity(a, b string) float64 {
	ta, tb := trigrams(NormTitle(a)), trigrams(NormTitle(b))
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	inter := 0
	for t := range ta {
		if tb[t] {
			inter++
		}
	}
	return float64(inter) / float64(len(ta)+len(tb)-inter)
}

func trigrams(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		p := "  " + w + " "
		r := []rune(p)
		for i := 0; i+3 <= len(r); i++ {
			out[string(r[i:i+3])] = true
		}
	}
	return out
}

// SimilarTitleThreshold: two headlines within 2 days with pg_trgm similarity ≥ this are one story.
const SimilarTitleThreshold = 0.6
