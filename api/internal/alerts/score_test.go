package alerts

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestChainAndSizeKey(t *testing.T) {
	var seen []string
	mk := func(tag string) Enricher {
		return func(_ context.Context, u uuid.UUID, kind string, _, _ *int64, p []byte) []byte {
			seen = append(seen, tag+":"+kind)
			return append(p, tag...)
		}
	}
	out := Chain(mk("a"), nil, mk("b"))(context.Background(), uuid.New(), "news_impact", nil, nil, []byte("x"))
	if string(out) != "xab" || len(seen) != 2 || seen[0] != "a:news_impact" {
		t.Fatalf("chain %q %v", out, seen)
	}
	for in, want := range map[string]string{"small (<1%)": "small", "Medium (1–3%)": "medium", "large": "large", "": ""} {
		if got := sizeKey(in); got != want {
			t.Errorf("sizeKey(%q) = %q", in, got)
		}
	}
}
