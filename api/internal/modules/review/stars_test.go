package review

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestToTarget(t *testing.T) {
	p, tg := d("100"), d("125")
	if v := toTarget(&p, &tg); v.String() != "25" {
		t.Fatal(v)
	}
	tg = d("80")
	if v := toTarget(&p, &tg); v.String() != "-20" {
		t.Fatal(v)
	}
	if toTarget(nil, &tg) != nil || toTarget(&p, nil) != nil {
		t.Fatal("nil inputs must give nil")
	}
}

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }
