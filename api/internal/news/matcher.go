package news

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Instrument is the slice of an instrument row the matcher needs.
type Instrument struct {
	ID      int64
	Symbol  string // NSE symbol ("" for BSE-only)
	BSECode string
	ISIN    string
	Name    string
	Kind    string // stock | etf | reit | invit | sgb | index
}

// Match is one company found in a headline.
type Match struct {
	InstrumentID int64
	Symbol       string
	Phrase       string // the text that matched
}

// Ambiguous: a group word ("Tata", "Adani", "HDFC") that no longer phrase explained; the AI
// fallback may pick from Candidates.
type Ambiguous struct {
	Word       string
	Candidates []int64
}

type dictEntry struct {
	id       int64
	common   bool // made only of common words: every word must be Capitalised in the original text
	priority int  // 0 = official core name / manual alias, 1 = derived variant
	// derived one-word alias ("Deep" from "Deep Industries"): only counts when followed by a company
	// context word ("Deep Industries shares", "Bosch shares climb", "GAIL plans ...").
	needsContext bool
}

// Dictionary matches company names, aliases and NSE symbols in headlines.
type Dictionary struct {
	phrases  map[string]dictEntry // normalized phrase ("tata steel") -> instrument
	maxWords int
	symbols  map[string]int64 // NSE symbol (upper) -> id, stocks/REITs/InvITs only
	byISIN   map[string]int64
	bySymbol map[string]int64 // every kind (filings)
	byBSE    map[string]int64
	groups   map[string][]int64 // group word -> companies whose name starts with it
	info     map[int64]Instrument
}

// manualAliases: popular short names → NSE symbol. Longer phrases still win ("ITC Hotels" beats
// "ITC", "Reliance Power" beats "Reliance").
var manualAliases = map[string]string{
	"reliance": "RELIANCE", "ril": "RELIANCE", "reliance infra": "RELINFRA", "reliance power": "RPOWER",
	"ambuja": "AMBUJACEM", "ambuja cements": "AMBUJACEM", "acc": "ACC", "britannia": "BRITANNIA", "trent": "TRENT", "jio financial": "JIOFIN",
	"sbi": "SBIN", "state bank": "SBIN",
	"l&t": "LT", "larsen": "LT", "l&t finance": "LTF", "l&t technology": "LTTS", "l&t tech": "LTTS",
	"m&m": "M&M", "m&m finance": "M&MFIN", "tech mahindra": "TECHM",
	"airtel": "BHARTIARTL", "bharti airtel": "BHARTIARTL",
	"hul": "HINDUNILVR", "hindustan unilever": "HINDUNILVR",
	"infosys": "INFY", "tcs": "TCS", "hcltech": "HCLTECH", "hcl tech": "HCLTECH", "hcl technologies": "HCLTECH",
	"kotak bank": "KOTAKBANK", "kotak mahindra": "KOTAKBANK", "kotak": "KOTAKBANK",
	"zomato": "ETERNAL", "eternal": "ETERNAL", "blinkit": "ETERNAL",
	"paytm": "PAYTM", "nykaa": "NYKAA", "dmart": "DMART", "d-mart": "DMART",
	"lic": "LICI", "life insurance corporation": "LICI",
	"indian oil": "IOC", "ioc": "IOC", "iocl": "IOC",
	"sun pharma": "SUNPHARMA", "dr reddy": "DRREDDY", "dr reddys": "DRREDDY",
	"ultratech": "ULTRACEMCO", "ultratech cement": "ULTRACEMCO",
	"nestle": "NESTLEIND", "nestle india": "NESTLEIND",
	"indigo": "INDIGO", "interglobe": "INDIGO",
	"vodafone idea": "IDEA", "power grid": "POWERGRID", "bajaj finance": "BAJFINANCE",
	"maruti": "MARUTI", "maruti suzuki": "MARUTI", "hero motocorp": "HEROMOTOCO",
	"tata motors": "TMCV", "tata motors pv": "TMPV", "tata motors passenger vehicles": "TMPV",
	"tata consumer": "TATACONSUM", "adani ent": "ADANIENT", "adani enterprises": "ADANIENT",
	"adani ports": "ADANIPORTS", "adani green": "ADANIGREEN", "adani energy": "ADANIENSOL",
	"adani total gas": "ATGL", "adani power": "ADANIPOWER",
	"icici bank": "ICICIBANK", "icici lombard": "ICICIGI", "icici pru life": "ICICILIFE", "icici prudential life": "ICICILIFE",
	"hdfc bank": "HDFCBANK", "hdfc life": "HDFCLIFE", "hdfc amc": "HDFCAMC",
	"sbi life": "SBILIFE", "sbi card": "SBICARD", "sbi cards": "SBICARD",
	"bajaj auto": "BAJAJ-AUTO", "bajaj finserv": "BAJAJFINSV", "bajaj housing": "BAJAJHFL", "bajaj housing finance": "BAJAJHFL",
	"coal india": "COALINDIA", "bharat electronics": "BEL", "hindustan aeronautics": "HAL",
	"jsw steel": "JSWSTEEL", "jsw energy": "JSWENERGY", "jindal steel": "JINDALSTEL",
	"asian paints": "ASIANPAINT", "pidilite": "PIDILITIND", "dabur": "DABUR", "marico": "MARICO",
}

// blockedPhrases never match on their own: they name the exchanges/indices far more often than the
// listed company (BSE Ltd, MCX Ltd). Their filings still match by ISIN/symbol.
var blockedPhrases = map[string]bool{"bse": true, "nse": true, "mcx": true, "sensex": true, "nifty": true,
	"multi commodity exchange": true, "multi commodity exchange of india": true}

// groupWords: names shared by many listed companies. Alone they don't identify one company.
var groupWords = map[string]bool{
	"tata": true, "adani": true, "bajaj": true, "mahindra": true, "birla": true, "godrej": true,
	"jindal": true, "jsw": true, "hinduja": true, "hdfc": true, "icici": true, "tvs": true, "piramal": true,
	"shriram": true, "murugappa": true, "vedanta": false, "axis": true, "aditya": true, "bharti": true,
}

// symbolBlock: NSE symbols that are also everyday acronyms in market headlines.
var symbolBlock = map[string]bool{
	"BSE": true, "NSE": true, "MCX": true, "IT": true, "IPO": true, "RBI": true, "GDP": true, "CEO": true,
	"CFO": true, "FII": true, "DII": true, "GST": true, "USA": true, "US": true, "UK": true, "EU": true, "AI": true,
	"EV": true, "PSU": true, "FMCG": true, "MF": true, "ETF": true, "FPI": true, "NBFC": true, "ONE": true,
	"NEW": true, "TOP": true, "BIG": true, "MAX": true, "BUY": true, "SELL": true, "HOLD": true, "LTD": true,
	"FY": true, "QIP": true, "OFS": true, "IIP": true, "CPI": true, "WPI": true, "PMI": true, "OPEC": true,
	"SIP": true, "EMI": true, "UPI": true, "PE": true, "VC": true, "IRDAI": true, "SEBI": true, "NCLT": true,
	"MSCI": true, "DIVI": false, "SUN": true, "GOLD": true, "STAR": true, "NIFTY": true, "SENSEX": true,
}

var (
	possRe    = regexp.MustCompile(`(?i)(\p{L})['’]s\b`)
	aposRe    = regexp.MustCompile(`['’‘]`)
	dotWordRe = regexp.MustCompile(`(\p{L})\.(\p{L})`)
)

type token struct {
	norm string
	orig string
}

// tokenize lower-cases and splits text into words; '&' and "and" become the token "&";
// possessives and dots inside abbreviations are dropped ("Dr. Reddy's" → dr reddy).
func tokenize(s string) []token {
	s = possRe.ReplaceAllString(s, "$1")
	s = aposRe.ReplaceAllString(s, "")
	for i := 0; i < 2; i++ {
		s = dotWordRe.ReplaceAllString(s, "$1$2")
	}
	var out []token
	var cur []rune
	flush := func() {
		if len(cur) == 0 {
			return
		}
		o := string(cur)
		n := strings.ToLower(o)
		if n == "and" {
			n = "&"
		}
		out = append(out, token{norm: n, orig: o})
		cur = cur[:0]
	}
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			cur = append(cur, r)
		case r == '&':
			// "L&T", "M&M" stay one token; a spaced "&" is its own token.
			if len(cur) > 0 {
				cur = append(cur, r)
			} else {
				out = append(out, token{norm: "&", orig: "&"})
			}
		default:
			flush()
		}
	}
	flush()
	// "M& M" artefacts: a trailing '&' inside a token is split off.
	for i := range out {
		if len(out[i].norm) > 1 && strings.HasSuffix(out[i].norm, "&") {
			out[i].norm = strings.TrimSuffix(out[i].norm, "&")
		}
	}
	return out
}

func normPhrase(s string) string {
	t := tokenize(s)
	p := make([]string, len(t))
	for i, x := range t {
		p[i] = x.norm
	}
	return strings.Join(p, " ")
}

var legalSuffix = map[string]bool{"limited": true, "ltd": true, "plc": true, "inc": true, "pvt": true, "private": true}
var genericTail = map[string]bool{
	"india": true, "co": true, "company": true, "corporation": true, "corp": true, "industries": true,
	"enterprises": true, "&": true, "the": true, "of": true, "international": true, "holdings": true,
	"global": true, "group": true, "services": true, "technologies": true, "solutions": true,
}

// variants returns the official core name (legal suffix removed) and shorter derived forms.
func variants(name string) (core string, derived []string) {
	t := tokenize(name)
	words := make([]string, 0, len(t))
	for _, x := range t {
		words = append(words, x.norm)
	}
	for len(words) > 1 && legalSuffix[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	if len(words) > 1 && words[0] == "the" {
		words = words[1:]
	}
	core = strings.Join(words, " ")
	w := words
	for len(w) > 1 && genericTail[w[len(w)-1]] {
		w = w[:len(w)-1]
		if !genericTail[w[len(w)-1]] {
			derived = append(derived, strings.Join(w, " "))
		}
	}
	return core, derived
}

func allCommon(p string) bool {
	for _, w := range strings.Fields(p) {
		if !commonWords[w] && w != "&" {
			return false
		}
	}
	return true
}

// NewDictionary builds the matcher from instruments (call once per run; ~3,600 rows).
func NewDictionary(ins []Instrument) *Dictionary {
	d := &Dictionary{
		phrases: map[string]dictEntry{}, symbols: map[string]int64{}, byISIN: map[string]int64{},
		bySymbol: map[string]int64{}, byBSE: map[string]int64{}, groups: map[string][]int64{}, info: map[int64]Instrument{},
	}
	matchable := func(k string) bool { return k == "stock" || k == "reit" || k == "invit" }
	derivedOwners := map[string]map[int64]bool{}
	// stable order so duplicate names resolve the same way every run
	sort.Slice(ins, func(i, j int) bool { return ins[i].ID < ins[j].ID })
	for _, in := range ins {
		d.info[in.ID] = in
		if in.ISIN != "" {
			d.byISIN[strings.ToUpper(in.ISIN)] = in.ID
		}
		if in.Symbol != "" {
			d.bySymbol[strings.ToUpper(in.Symbol)] = in.ID
		}
		if in.BSECode != "" {
			d.byBSE[in.BSECode] = in.ID
		}
		if !matchable(in.Kind) {
			continue
		}
		if s := strings.ToUpper(in.Symbol); len(s) >= 3 && !symbolBlock[s] && !commonWords[strings.ToLower(s)] {
			d.symbols[s] = in.ID
		}
		core, der := variants(in.Name)
		if core != "" && !blockedPhrases[core] && !(len(strings.Fields(core)) == 1 && (len(core) < 3)) {
			if _, ok := d.phrases[core]; !ok {
				d.phrases[core] = dictEntry{id: in.ID, common: allCommon(core)}
			}
		}
		for _, v := range der {
			if v == core || v == "" {
				continue
			}
			if derivedOwners[v] == nil {
				derivedOwners[v] = map[int64]bool{}
			}
			derivedOwners[v][in.ID] = true
		}
		first := strings.Fields(core)
		if len(first) > 0 && groupWords[first[0]] {
			d.groups[first[0]] = append(d.groups[first[0]], in.ID)
		}
	}
	for v, owners := range derivedOwners {
		if len(owners) != 1 || groupWords[v] {
			continue
		}
		if _, taken := d.phrases[v]; taken {
			continue // an official name of another company
		}
		if len(strings.Fields(v)) == 1 && len(v) < 4 {
			continue
		}
		for id := range owners {
			d.phrases[v] = dictEntry{id: id, priority: 1, common: allCommon(v), needsContext: len(strings.Fields(v)) == 1}
		}
	}
	for alias, sym := range manualAliases {
		if id, ok := d.bySymbol[sym]; ok {
			p := normPhrase(alias)
			d.phrases[p] = dictEntry{id: id, common: allCommon(p)}
		}
	}
	for p := range d.phrases {
		if n := len(strings.Fields(p)); n > d.maxWords {
			d.maxWords = n
		}
	}
	return d
}

// Info returns the instrument for an id.
func (d *Dictionary) Info(id int64) (Instrument, bool) { i, ok := d.info[id]; return i, ok }

// ByISIN / BySymbol / ByBSECode resolve filings (exact identifiers, every instrument kind).
func (d *Dictionary) ByISIN(isin string) (int64, bool) {
	id, ok := d.byISIN[strings.ToUpper(strings.TrimSpace(isin))]
	return id, ok
}
func (d *Dictionary) BySymbol(s string) (int64, bool) {
	id, ok := d.bySymbol[strings.ToUpper(strings.TrimSpace(s))]
	return id, ok
}
func (d *Dictionary) ByBSECode(c string) (int64, bool) {
	id, ok := d.byBSE[strings.TrimSpace(c)]
	return id, ok
}

// MatchFiling: ISIN first, then NSE symbol / BSE code.
func (d *Dictionary) MatchFiling(f Filing) (int64, bool) {
	if id, ok := d.ByISIN(f.ISIN); ok && f.ISIN != "" {
		return id, true
	}
	if f.Exchange == "BSE" {
		if id, ok := d.ByBSECode(f.Symbol); ok {
			return id, true
		}
	} else if id, ok := d.BySymbol(f.Symbol); ok {
		return id, true
	}
	// BSE rows carry no ISIN and most instruments have no bse_code yet: fall back to the company name
	// as filed ("Force Motors Ltd-$"), accepted only when it names exactly one company.
	if f.CompanyName != "" {
		ms, _ := d.Match(strings.NewReplacer("-$", "", "$", "").Replace(f.CompanyName))
		if len(ms) == 1 {
			return ms[0].InstrumentID, true
		}
	}
	return 0, false
}

func isCapitalised(s string) bool {
	for _, r := range s {
		return unicode.IsUpper(r) || unicode.IsDigit(r)
	}
	return false
}

func allCapitalised(ts []token) bool {
	for _, t := range ts {
		if t.norm != "&" && t.norm != "of" && !isCapitalised(t.orig) {
			return false
		}
	}
	return true
}

func mostlyUpper(s string) bool {
	up, lo := 0, 0
	for _, r := range s {
		if unicode.IsUpper(r) {
			up++
		} else if unicode.IsLower(r) {
			lo++
		}
	}
	return up > lo
}

// Match finds companies in a headline: longest phrase first, then NSE symbols written in capitals.
// Group words left unexplained are returned as Ambiguous (for the optional AI step).
func (d *Dictionary) Match(text string) ([]Match, []Ambiguous) {
	toks := tokenize(text)
	used := make([]bool, len(toks))
	seen := map[int64]bool{}
	var out []Match
	upperText := mostlyUpper(text)
	for i := 0; i < len(toks); i++ {
		if used[i] {
			continue
		}
		for n := min(d.maxWords, len(toks)-i); n >= 1; n-- {
			parts := make([]string, n)
			for k := 0; k < n; k++ {
				parts[k] = toks[i+k].norm
			}
			p := strings.Join(parts, " ")
			e, ok := d.phrases[p]
			if !ok {
				continue
			}
			if e.common && !upperText && !allCapitalised(toks[i:i+n]) {
				continue
			}
			if e.needsContext && (i+1 >= len(toks) || !companyContext[toks[i+1].norm]) {
				continue
			}
			if n == 1 && commonWords[p] && i == 0 && !upperText && toks[i].orig != strings.ToUpper(toks[i].orig) {
				// sentence-initial common word ("Eternal gains...") is ambiguous; accept only if the
				// next token is clearly a company context word.
				if i+1 >= len(toks) || !companyContext[toks[i+1].norm] {
					continue
				}
			}
			for k := 0; k < n; k++ {
				used[i+k] = true
			}
			if !seen[e.id] {
				seen[e.id] = true
				in := d.info[e.id]
				out = append(out, Match{InstrumentID: e.id, Symbol: in.Symbol, Phrase: p})
			}
			i += n - 1
			break
		}
	}
	if !upperText {
		for i, t := range toks {
			if used[i] {
				continue
			}
			if id, ok := d.symbols[t.orig]; ok && t.orig == strings.ToUpper(t.orig) {
				used[i] = true
				if !seen[id] {
					seen[id] = true
					out = append(out, Match{InstrumentID: id, Symbol: d.info[id].Symbol, Phrase: t.orig})
				}
			}
		}
	}
	// "Buy L&T; target of Rs 4700: Motilal Oswal" — the broker after the last colon is a source, not
	// the subject.
	if lc := strings.LastIndex(text, ":"); lc > 0 && len(out) > 1 && strings.Contains(strings.ToLower(text), "target") {
		tail := " " + normPhrase(text[lc+1:]) + " "
		var keep []Match
		for _, m := range out {
			if !strings.Contains(tail, " "+m.Phrase+" ") && !strings.Contains(tail, " "+strings.ToLower(m.Phrase)+" ") {
				keep = append(keep, m)
			}
		}
		if len(keep) > 0 {
			out = keep
		}
	}
	var amb []Ambiguous
	for i, t := range toks {
		if used[i] || !groupWords[t.norm] || len(d.groups[t.norm]) == 0 {
			continue
		}
		amb = append(amb, Ambiguous{Word: t.orig, Candidates: d.groups[t.norm]})
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out, amb
}

// companyContext: words that, right after a capitalised common word, show it is a company name.
var companyContext = map[string]bool{
	"announces":    true,
	"arm":          true,
	"bags":         true,
	"board":        true,
	"ceo":          true,
	"cfo":          true,
	"climbs":       true,
	"declares":     true,
	"drops":        true,
	"falls":        true,
	"gains":        true,
	"gets":         true,
	"hits":         true,
	"inc":          true,
	"jumps":        true,
	"limited":      true,
	"ltd":          true,
	"management":   true,
	"md":           true,
	"net":          true,
	"order":        true,
	"orders":       true,
	"plans":        true,
	"plunges":      true,
	"posts":        true,
	"profit":       true,
	"promoter":     true,
	"promoters":    true,
	"q1":           true,
	"q2":           true,
	"q3":           true,
	"q4":           true,
	"rallies":      true,
	"reports":      true,
	"results":      true,
	"rises":        true,
	"says":         true,
	"secures":      true,
	"share":        true,
	"shareholders": true,
	"shares":       true,
	"signs":        true,
	"sinks":        true,
	"slips":        true,
	"soars":        true,
	"stake":        true,
	"stock":        true,
	"stocks":       true,
	"surges":       true,
	"tanks":        true,
	"to":           true,
	"unit":         true,
	"wins":         true,
}
