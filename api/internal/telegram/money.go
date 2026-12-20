package telegram

import (
	"strings"

	"github.com/shopspring/decimal"
)

// INR formats with Indian digit grouping: 1234567.5 → "₹12,34,567.50" (places decimals).
func INR(d decimal.Decimal, places int32) string {
	neg := d.IsNegative()
	s := d.Abs().StringFixed(places)
	intPart, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	n := len(intPart)
	if n > 3 {
		head, tail := intPart[:n-3], intPart[n-3:]
		var groups []string
		for len(head) > 2 {
			groups = append([]string{head[len(head)-2:]}, groups...)
			head = head[:len(head)-2]
		}
		if head != "" {
			groups = append([]string{head}, groups...)
		}
		b.WriteString(strings.Join(groups, ",") + "," + tail)
	} else {
		b.WriteString(intPart)
	}
	out := "₹" + b.String()
	if frac != "" {
		out += "." + frac
	}
	if neg {
		return "−" + out
	}
	return out
}

// SignedINR: "+₹2,345" / "−₹2,345".
func SignedINR(d decimal.Decimal, places int32) string {
	if d.IsNegative() {
		return INR(d, places)
	}
	return "+" + INR(d, places)
}

// Pct: "+1.23%" / "−1.23%".
func Pct(d decimal.Decimal) string {
	s := d.Abs().StringFixed(2) + "%"
	if d.IsNegative() {
		return "−" + s
	}
	return "+" + s
}

// Arrow: ▲ / ▼ / ▬ by sign.
func Arrow(d decimal.Decimal) string {
	switch {
	case d.IsPositive():
		return UpArrow
	case d.IsNegative():
		return DownArrow
	}
	return FlatArrow
}
