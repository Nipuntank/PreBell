package mutualfunds

import (
	"context"
	"testing"

	"prebell/api/internal/modules/modtest"
)

func TestFundHoldings(t *testing.T) {
	pool := modtest.Pool(t)
	defer pool.Close()
	ctx := context.Background()
	var code int32
	if err := pool.QueryRow(ctx, `select scheme_code from mf_holding limit 1`).Scan(&code); err != nil {
		t.Skip("no fund holdings loaded")
	}
	out, err := loadFundHoldings(ctx, pool, code)
	if err != nil {
		t.Fatal(err)
	}
	if out.AsOfMonth == nil || len(out.Positions) == 0 || len(out.Sectors) == 0 {
		t.Fatalf("%+v", out)
	}
	for i := 1; i < len(out.Positions); i++ {
		if out.Positions[i].WeightPct > out.Positions[i-1].WeightPct {
			t.Fatal("positions not sorted by weight")
		}
	}
	empty, err := loadFundHoldings(ctx, pool, -1)
	if err != nil || empty.AsOfMonth != nil || empty.Positions == nil {
		t.Fatalf("unknown scheme → empty lists: %+v %v", empty, err)
	}
}
