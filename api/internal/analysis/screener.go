package analysis

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Screener: user filters → one parameterised SQL statement. Field names and operators come from a
// fixed whitelist and every value is a bind parameter ($n), so user input never reaches the SQL text.

type ScreenFilter struct {
	Field string          `json:"field"`
	Op    string          `json:"op"` // gte | lte | between | in | eq
	Value json.RawMessage `json:"value"`
}

type ScreenRequest struct {
	Filters  []ScreenFilter `json:"filters"`
	Universe string         `json:"universe"` // nifty500 (default) | all
	Sort     string         `json:"sort"`     // "<field>_asc" | "<field>_desc"
	Limit    int            `json:"limit"`
}

type fieldKind int

const (
	numField fieldKind = iota
	textField
	boolField
)

type ScreenField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // number | text | bool
	Unit  string `json:"unit,omitempty"`
	Help  string `json:"help,omitempty"`
	kind  fieldKind
	// options for text fields with a closed set
	Options []string `json:"options,omitempty"`
}

// ScreenFields is the whitelist. The SQL column of each field is its Key in the base CTE.
var ScreenFields = []ScreenField{
	{Key: "mcap_cr", Label: "Market cap", Kind: "number", Unit: "₹ cr", kind: numField},
	{Key: "mcap_bucket", Label: "Market-cap bucket", Kind: "text", kind: textField, Options: []string{"large", "mid", "small", "micro"}},
	{Key: "sector", Label: "Sector", Kind: "text", kind: textField},
	{Key: "pe", Label: "P/E", Kind: "number", kind: numField, Help: "Price ÷ latest annual EPS (or Phase 5 valuation)"},
	{Key: "pb", Label: "P/B", Kind: "number", kind: numField},
	{Key: "roe", Label: "ROE", Kind: "number", Unit: "%", kind: numField, Help: "PAT ÷ equity, latest fiscal year"},
	{Key: "roce", Label: "ROCE", Kind: "number", Unit: "%", kind: numField, Help: "EBIT (or EBITDA) ÷ (equity + debt)"},
	{Key: "de", Label: "Debt / equity", Kind: "number", kind: numField},
	{Key: "return_1y", Label: "1Y return", Kind: "number", Unit: "%", kind: numField},
	{Key: "return_1m", Label: "1M return", Kind: "number", Unit: "%", kind: numField},
	{Key: "off_high_pct", Label: "Below 52-week high", Kind: "number", Unit: "%", kind: numField, Help: "0 = at the high; 20 = 20% below it"},
	{Key: "price", Label: "Price", Kind: "number", Unit: "₹", kind: numField},
	{Key: "score", Label: "Score (0–100)", Kind: "number", kind: numField, Help: "Phase 5 total score, when computed"},
	{Key: "signal", Label: "Signal", Kind: "text", kind: textField, Options: []string{"buy", "accumulate", "hold", "wait", "avoid"}},
	{Key: "is_nifty500", Label: "In Nifty 500", Kind: "bool", kind: boolField},
}

func screenField(key string) (ScreenField, bool) {
	for _, f := range ScreenFields {
		if f.Key == key {
			return f, true
		}
	}
	return ScreenField{}, false
}

// ScreenCaps says which optional tables exist (Phase 5's valuation_daily).
type ScreenCaps struct{ HasValuation bool }

const maxScreenFilters = 20

// BuildScreenSQL returns the statement and its arguments. Columns:
// instrument_id, symbol, name, sector, mcap_bucket, is_nifty500, price, change_pct, return_1m, return_1y,
// high_52w, off_high_pct, mcap_cr, pe, pb, roe, roce, de, score, signal, total_count.
func BuildScreenSQL(req ScreenRequest, caps ScreenCaps) (string, []any, error) {
	if len(req.Filters) > maxScreenFilters {
		return "", nil, fmt.Errorf("at most %d filters", maxScreenFilters)
	}
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	var conds []string
	for i, f := range req.Filters {
		fd, ok := screenField(f.Field)
		if !ok {
			return "", nil, fmt.Errorf("filter %d: unknown field %q", i+1, f.Field)
		}
		col := fd.Key // whitelisted identifier
		switch fd.kind {
		case numField:
			switch f.Op {
			case "gte", "lte", "eq":
				v, err := num(f.Value)
				if err != nil {
					return "", nil, fmt.Errorf("filter %d (%s): %v", i+1, fd.Label, err)
				}
				op := map[string]string{"gte": ">=", "lte": "<=", "eq": "="}[f.Op]
				conds = append(conds, fmt.Sprintf("%s %s %s::numeric", col, op, arg(v)))
			case "between":
				var pair []json.RawMessage
				if err := json.Unmarshal(f.Value, &pair); err != nil || len(pair) != 2 {
					return "", nil, fmt.Errorf("filter %d (%s): between needs [min, max]", i+1, fd.Label)
				}
				lo, err1 := num(pair[0])
				hi, err2 := num(pair[1])
				if err1 != nil || err2 != nil || lo > hi {
					return "", nil, fmt.Errorf("filter %d (%s): between needs two numbers, min ≤ max", i+1, fd.Label)
				}
				conds = append(conds, fmt.Sprintf("%s between %s::numeric and %s::numeric", col, arg(lo), arg(hi)))
			default:
				return "", nil, fmt.Errorf("filter %d (%s): operator must be gte, lte, eq or between", i+1, fd.Label)
			}
		case textField:
			var vals []string
			switch f.Op {
			case "eq":
				var s string
				if err := json.Unmarshal(f.Value, &s); err != nil {
					return "", nil, fmt.Errorf("filter %d (%s): value must be text", i+1, fd.Label)
				}
				vals = []string{s}
			case "in":
				if err := json.Unmarshal(f.Value, &vals); err != nil || len(vals) == 0 || len(vals) > 100 {
					return "", nil, fmt.Errorf("filter %d (%s): value must be a list of 1–100 texts", i+1, fd.Label)
				}
			default:
				return "", nil, fmt.Errorf("filter %d (%s): operator must be eq or in", i+1, fd.Label)
			}
			for j := range vals {
				vals[j] = strings.TrimSpace(vals[j])
				if len(vals[j]) > 120 {
					return "", nil, fmt.Errorf("filter %d (%s): value too long", i+1, fd.Label)
				}
				if fd.Options != nil && !contains(fd.Options, strings.ToLower(vals[j])) {
					return "", nil, fmt.Errorf("filter %d (%s): %q is not one of %s", i+1, fd.Label, vals[j], strings.Join(fd.Options, ", "))
				}
				if fd.Options != nil {
					vals[j] = strings.ToLower(vals[j])
				}
			}
			conds = append(conds, fmt.Sprintf("%s = any(%s::text[])", col, arg(vals)))
		case boolField:
			var b bool
			if f.Op != "eq" || json.Unmarshal(f.Value, &b) != nil {
				return "", nil, fmt.Errorf("filter %d (%s): use eq true/false", i+1, fd.Label)
			}
			conds = append(conds, fmt.Sprintf("%s = %s::boolean", col, arg(b)))
		}
	}

	universe := "and i.is_nifty500"
	switch req.Universe {
	case "", "nifty500":
	case "all":
		universe = ""
	default:
		return "", nil, errors.New("universe must be nifty500 or all")
	}

	order := "mcap_cr desc nulls last, symbol"
	if req.Sort != "" {
		i := strings.LastIndex(req.Sort, "_")
		if i <= 0 {
			return "", nil, errors.New("sort must look like <field>_asc or <field>_desc")
		}
		fd, ok := screenField(req.Sort[:i])
		dir := req.Sort[i+1:]
		if !ok || (dir != "asc" && dir != "desc") || fd.kind == boolField {
			return "", nil, errors.New("unknown sort")
		}
		order = fmt.Sprintf("%s %s nulls last, symbol", fd.Key, dir)
	}
	limit := req.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	mcap := "case when (fa.j->>'shares_out')::numeric > 0 then round(st.close * (fa.j->>'shares_out')::numeric, 2) end"
	pe := "case when (fa.j->>'eps')::numeric > 0 then round(st.close / (fa.j->>'eps')::numeric, 2) end"
	pb := "case when (fa.j->>'equity')::numeric > 0 and (fa.j->>'shares_out')::numeric > 0 then round(st.close * (fa.j->>'shares_out')::numeric / (fa.j->>'equity')::numeric, 2) end"
	valJoin := ""
	if caps.HasValuation {
		mcap = "coalesce(va.mcap_cr, " + mcap + ")"
		pe = "coalesce(va.pe, " + pe + ")"
		pb = "coalesce(va.pb, " + pb + ")"
		valJoin = "left join lateral (select v.mcap_cr, v.pe, v.pb from valuation_daily v where v.instrument_id = i.id order by v.val_date desc limit 1) va on true"
	}
	where := ""
	if len(conds) > 0 {
		where = "where " + strings.Join(conds, " and ")
	}
	sql := `with base as (
  select i.id as instrument_id, i.nse_symbol as symbol, i.name, coalesce(i.sector, 'Unknown') as sector, i.mcap_bucket, i.is_nifty500,
         st.close as price, st.change_pct, st.return_1m, st.return_1y, st.high_52w,
         case when st.high_52w > 0 then round((1 - st.close / st.high_52w) * 100, 2) end as off_high_pct,
         ` + mcap + ` as mcap_cr,
         ` + pe + ` as pe,
         ` + pb + ` as pb,
         case when (fa.j->>'equity')::numeric > 0 then round((fa.j->>'pat')::numeric / (fa.j->>'equity')::numeric * 100, 2) end as roe,
         case when (fa.j->>'equity')::numeric + coalesce((fa.j->>'total_debt')::numeric, 0) > 0
              then round(coalesce((fa.j->>'ebit')::numeric, (fa.j->>'ebitda')::numeric)
                         / ((fa.j->>'equity')::numeric + coalesce((fa.j->>'total_debt')::numeric, 0)) * 100, 2) end as roce,
         case when (fa.j->>'equity')::numeric > 0 then round(coalesce((fa.j->>'total_debt')::numeric, 0) / (fa.j->>'equity')::numeric, 2) end as de,
         sc.total as score, sg.signal
  from instrument i
  join instrument_stat st on st.instrument_id = i.id
  left join lateral (select to_jsonb(f) as j from fundamental_annual f where f.instrument_id = i.id order by f.fiscal_year desc limit 1) fa on true
  ` + valJoin + `
  left join lateral (select s.total from score_daily s where s.instrument_id = i.id order by s.score_date desc limit 1) sc on true
  left join lateral (select g.signal from signal_daily g where g.instrument_id = i.id order by g.signal_date desc limit 1) sg on true
  where i.kind = 'stock' and i.is_active ` + universe + `
)
select instrument_id, symbol, name, sector, mcap_bucket, is_nifty500, price, change_pct, return_1m, return_1y, high_52w,
       off_high_pct, mcap_cr, pe, pb, roe, roce, de, score, signal, count(*) over () as total_count
from base ` + where + `
order by ` + order + `
limit ` + arg(limit)
	return sql, args, nil
}

func num(raw json.RawMessage) (float64, error) {
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("value must be a number")
	}
	if math.Abs(v) > 1e12 {
		return 0, errors.New("value out of range")
	}
	return v, nil
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// NewMatches returns ids in now that were not in before (sorted).
func NewMatches(before, now []int64) []int64 {
	seen := map[int64]bool{}
	for _, b := range before {
		seen[b] = true
	}
	out := []int64{}
	for _, n := range now {
		if !seen[n] {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
