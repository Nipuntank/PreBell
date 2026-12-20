// Package analysis holds Phase 6's pure portfolio-analysis maths: look-through exposure, MF overlap,
// risk metrics, concentration warnings, Regular-vs-Direct cost check, SIP tracker, dividend income,
// rebalancing, the screener SQL builder and the "add buy dates" conversion check.
// No database access here (see internal/analysis/store). Amounts are ₹ as float64 (display maths);
// exact money stays in internal/portfolio.
package analysis

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// Prefs are the user's analysis knobs (profile.analysis_prefs). Zero / missing fields take defaults.
type Prefs struct {
	StockMaxPct    float64 `json:"stockMaxPct"`    // one stock above this % of the portfolio → warning
	SectorMaxPct   float64 `json:"sectorMaxPct"`   // one sector above this % → warning
	FundOverlapPct float64 `json:"fundOverlapPct"` // two funds sharing more than this % of weight → warning
	RiskFreePct    float64 `json:"riskFreePct"`    // annual, for Sharpe
	DriftPct       float64 `json:"driftPct"`       // rebalance: |actual - target| above this → notice
}

func DefaultPrefs() Prefs {
	return Prefs{StockMaxPct: 10, SectorMaxPct: 25, FundOverlapPct: 50, RiskFreePct: 6.5, DriftPct: 5}
}

// ParsePrefs merges stored jsonb over the defaults; invalid values fall back to the default.
func ParsePrefs(raw []byte) Prefs {
	p := DefaultPrefs()
	var in map[string]float64
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return p
	}
	set := func(dst *float64, key string, lo, hi float64) {
		if v, ok := in[key]; ok && !math.IsNaN(v) && v >= lo && v <= hi {
			*dst = v
		}
	}
	set(&p.StockMaxPct, "stockMaxPct", 1, 100)
	set(&p.SectorMaxPct, "sectorMaxPct", 1, 100)
	set(&p.FundOverlapPct, "fundOverlapPct", 1, 100)
	set(&p.RiskFreePct, "riskFreePct", 0, 20)
	set(&p.DriftPct, "driftPct", 0.5, 50)
	return p
}

// Validate reports the first out-of-range field ("" when fine).
func (p Prefs) Validate() string {
	switch {
	case p.StockMaxPct < 1 || p.StockMaxPct > 100:
		return "stockMaxPct must be 1–100"
	case p.SectorMaxPct < 1 || p.SectorMaxPct > 100:
		return "sectorMaxPct must be 1–100"
	case p.FundOverlapPct < 1 || p.FundOverlapPct > 100:
		return "fundOverlapPct must be 1–100"
	case p.RiskFreePct < 0 || p.RiskFreePct > 20:
		return "riskFreePct must be 0–20"
	case p.DriftPct < 0.5 || p.DriftPct > 50:
		return "driftPct must be 0.5–50"
	}
	return ""
}

func round(x float64, n int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	p := math.Pow(10, float64(n))
	return math.Round(x*p) / p
}

func pct(part, total float64) float64 {
	if total == 0 {
		return 0
	}
	return part / total * 100
}

func day(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }

// INR formats a rupee amount the Indian way (12,34,567), no decimals.
func INR(x float64) string {
	neg := x < 0
	n := int64(math.Round(math.Abs(x)))
	s := fmt.Sprintf("%d", n)
	if len(s) > 3 {
		head, tail := s[:len(s)-3], s[len(s)-3:]
		var parts []string
		for len(head) > 2 {
			parts = append([]string{head[len(head)-2:]}, parts...)
			head = head[:len(head)-2]
		}
		if head != "" {
			parts = append([]string{head}, parts...)
		}
		s = strings.Join(parts, ",") + "," + tail
	}
	if neg {
		return "-" + s
	}
	return s
}
