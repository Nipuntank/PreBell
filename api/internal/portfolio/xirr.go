// Package portfolio holds the pure portfolio maths: FIFO lots, average cost, XIRR, corporate actions,
// valuation, allocation, SIP schedules and import diffing. No database access here.
package portfolio

import (
	"errors"
	"math"
	"sort"
	"time"
)

// Flow is one dated cash flow: negative = money in (buy), positive = money out (sell, dividend, value today).
type Flow struct {
	Date   time.Time
	Amount float64
}

var ErrXIRRNoSolution = errors.New("xirr: no solution")

// XIRR returns the annualised internal rate of return (0.12 = 12%) for irregular cash flows,
// using the same convention as Excel XIRR (actual days / 365, first flow date as t0).
// Newton-Raphson first; falls back to bisection when Newton fails to converge.
func XIRR(flows []Flow) (float64, error) {
	if len(flows) < 2 {
		return 0, ErrXIRRNoSolution
	}
	fs := append([]Flow(nil), flows...)
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Date.Before(fs[j].Date) })
	hasPos, hasNeg := false, false
	for _, f := range fs {
		if f.Amount > 0 {
			hasPos = true
		} else if f.Amount < 0 {
			hasNeg = true
		}
	}
	if !hasPos || !hasNeg {
		return 0, ErrXIRRNoSolution
	}
	t0 := fs[0].Date
	years := make([]float64, len(fs))
	for i, f := range fs {
		years[i] = f.Date.Sub(t0).Hours() / 24 / 365
	}
	npv := func(r float64) float64 {
		s := 0.0
		for i, f := range fs {
			s += f.Amount / math.Pow(1+r, years[i])
		}
		return s
	}
	dnpv := func(r float64) float64 {
		s := 0.0
		for i, f := range fs {
			s -= years[i] * f.Amount / math.Pow(1+r, years[i]+1)
		}
		return s
	}

	// Newton from a few starting guesses.
	for _, guess := range []float64{0.1, 0.0, -0.5, 1.0} {
		r := guess
		for i := 0; i < 100; i++ {
			v, d := npv(r), dnpv(r)
			if d == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
				break
			}
			next := r - v/d
			if next <= -1 {
				next = (r - 1) / 2 // stay inside the domain
			}
			if math.Abs(next-r) < 1e-10 {
				if math.Abs(npv(next)) < 1e-6*maxAbs(fs) {
					return next, nil
				}
				break
			}
			r = next
		}
	}

	// Bisection: find a sign change between -0.9999 and an expanding upper bound.
	lo, hi := -0.9999, 1.0
	flo := npv(lo)
	fhi := npv(hi)
	for k := 0; k < 60 && sign(flo) == sign(fhi); k++ {
		hi *= 2
		fhi = npv(hi)
		if math.IsInf(fhi, 0) || math.IsNaN(fhi) {
			return 0, ErrXIRRNoSolution
		}
	}
	if sign(flo) == sign(fhi) {
		return 0, ErrXIRRNoSolution
	}
	for i := 0; i < 300; i++ {
		mid := (lo + hi) / 2
		fm := npv(mid)
		if math.Abs(fm) < 1e-9*maxAbs(fs) || (hi-lo) < 1e-12 {
			return mid, nil
		}
		if sign(fm) == sign(flo) {
			lo, flo = mid, fm
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2, nil
}

func sign(x float64) int {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

func maxAbs(fs []Flow) float64 {
	m := 1.0
	for _, f := range fs {
		if a := math.Abs(f.Amount); a > m {
			m = a
		}
	}
	return m
}
