package news

import (
	"testing"
)

func TestOutcome(t *testing.T) {
	at, up, down := 100.0, 103.0, 98.0
	if ch, fav := outcome("positive", &at, &up); ch == nil || *ch != 3 || fav == nil || !*fav {
		t.Fatal("positive up")
	}
	if _, fav := outcome("negative", &at, &down); fav == nil || !*fav {
		t.Fatal("negative down is favourable")
	}
	if _, fav := outcome("mixed", &at, &up); fav != nil {
		t.Fatal("mixed not scored")
	}
	if ch, _ := outcome("positive", nil, &up); ch != nil {
		t.Fatal("no price at pick")
	}
}
