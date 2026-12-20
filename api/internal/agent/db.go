package agent

import (
	"context"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Querier is the slice of pgx the agent needs (pool, conn or tx — tests use a rolled-back tx).
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func r2(x float64) float64 { return math.Round(x*100) / 100 }

func rp(x *float64) *float64 {
	if x == nil || math.IsNaN(*x) || math.IsInf(*x, 0) {
		return nil
	}
	v := r2(*x)
	return &v
}

func ds(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

func dstr(t time.Time) string { return t.Format("2006-01-02") }

func pct(a, b *float64) *float64 {
	if a == nil || b == nil || *b == 0 {
		return nil
	}
	v := r2((*a / *b - 1) * 100)
	return &v
}

func pow(a, b float64) float64 { return math.Pow(a, b) }
