package httpx

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"
)

// Date is the calendar day of t as a pgtype.Date.
func Date(t time.Time) pgtype.Date {
	return pgtype.Date{Time: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}

// DateStr formats a date as YYYY-MM-DD (nil when not set).
func DateStr(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format("2006-01-02")
	return &s
}

// Dec unwraps a NullDecimal (nil when not set).
func Dec(d decimal.NullDecimal) *decimal.Decimal {
	if !d.Valid {
		return nil
	}
	v := d.Decimal
	return &v
}

// Pct is the % change from prev to cur, 2 decimals (nil when prev is zero).
func Pct(cur, prev decimal.Decimal) *decimal.Decimal {
	if prev.IsZero() {
		return nil
	}
	v := cur.Sub(prev).Div(prev).Mul(decimal.NewFromInt(100)).Round(2)
	return &v
}
