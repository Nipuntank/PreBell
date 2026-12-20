package news

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
)

func loadDict(t *testing.T) *Dictionary {
	t.Helper()
	b, err := os.ReadFile("testdata/instruments.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		ID     int64  `json:"id"`
		Symbol string `json:"symbol"`
		ISIN   string `json:"isin"`
		Name   string `json:"name"`
		Kind   string `json:"kind"`
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	ins := make([]Instrument, len(rows))
	for i, r := range rows {
		ins[i] = Instrument{ID: r.ID, Symbol: r.Symbol, ISIN: r.ISIN, Name: r.Name, Kind: r.Kind}
	}
	return NewDictionary(ins)
}

// Real-looking headlines (several taken from the live feeds on 2026-12-01) with the exact set of
// NSE symbols a careful reader would tag. Empty = no single company.
var matchCases = []struct {
	title string
	want  []string
	amb   bool // expect an ambiguous group word
}{
	{"British American Tobacco exits ITC Hotels, offloads 6.3% stake for Rs 2,340 crore", []string{"ITCHOTELS"}, false},
	{"ITC shares slip 2% after cigarette tax hike", []string{"ITC"}, false},
	{"ITC, ITC Hotels in focus as BAT sells stake", []string{"ITC", "ITCHOTELS"}, false},
	{"Tata group stocks fall as Tata Sons IPO talk fades", nil, true},
	{"Tata Steel Q2 results: Net profit jumps 40% YoY", []string{"TATASTEEL"}, false},
	{"Tata Motors Passenger Vehicles posts November sales of 47,000 units", []string{"TMPV"}, false},
	{"TCS bags $1 billion deal from UK insurer", []string{"TCS"}, false},
	{"Reliance Power shares hit upper circuit; Reliance Infra also rallies", []string{"RPOWER", "RELINFRA"}, false},
	{"Reliance to invest Rs 50,000 crore in green energy, says Ambani", []string{"RELIANCE"}, false},
	{"HDFC Bank raises Rs 10,000 crore via infra bonds", []string{"HDFCBANK"}, false},
	{"HDFC group firms see FPI selling", nil, true},
	{"SBI cuts lending rates by 25 bps; SBI Life gains", []string{"SBIN", "SBILIFE"}, false},
	{"L&T wins 'mega' order worth over Rs 15,000 crore", []string{"LT"}, false},
	{"Larsen & Toubro arm bags orders in Middle East", []string{"LT"}, false},
	{"M&M Q2 profit rises 20%, Mahindra & Mahindra Financial Services slips", []string{"M&M", "M&MFIN"}, false},
	{"Dr. Reddy's recalls 20,000 bottles of generic drug in US", []string{"DRREDDY"}, false},
	{"Sensex ends 300 points higher; BSE midcap index gains 1%", nil, false},
	{"Gold prices rise as dollar weakens; silver steady", nil, false},
	{"Infosys, Wipro, HCLTech lead IT rally on weak rupee", []string{"INFY", "WIPRO", "HCLTECH"}, false},
	{"Eternal shares jump 5% as Blinkit orders surge", []string{"ETERNAL"}, false},
	{"An eternal debate: growth or value investing?", nil, false},
	{"Coal India declares interim dividend of Rs 15.75 per share", []string{"COALINDIA"}, false},
	{"Bank of India, Central Bank of India shares rally after Q2", []string{"BANKINDIA", "CENTRALBK"}, false},
	{"RBI keeps repo rate unchanged at 5.5%; banks steady", nil, false},
	{"Adani Ports to acquire Australian terminal for $2.4 billion", []string{"ADANIPORTS"}, false},
	{"Adani stocks under pressure after US indictment report", nil, true},
	{"Kotak Mahindra Bank names new CEO", []string{"KOTAKBANK"}, false},
	{"Bharti Airtel and Bharti Hexacom raise tariffs", []string{"BHARTIARTL", "BHARTIHEXA"}, false},
	{"Hindustan Aeronautics bags Rs 62,000 crore contract for 97 LCA Mk1A jets", []string{"HAL"}, false},
	{"Vedanta Aluminium Metal lists on bourses after demerger", []string{"VAML"}, false},
	{"Titan Q2: jewellery sales up 18%", []string{"TITAN"}, false},
	{"Power Grid commissions new transmission line", []string{"POWERGRID"}, false},
	{"Indian Hotels to open 20 new Taj properties", []string{"INDHOTEL"}, false},
}

func TestMatcherPrecision(t *testing.T) {
	d := loadDict(t)
	if len(matchCases) < 20 {
		t.Fatal("need ≥ 20 cases")
	}
	tp, fp, fn := 0, 0, 0
	for _, c := range matchCases {
		ms, amb := d.Match(c.title)
		var got []string
		for _, m := range ms {
			got = append(got, m.Symbol)
		}
		sort.Strings(got)
		want := append([]string(nil), c.want...)
		sort.Strings(want)
		wantSet := map[string]bool{}
		for _, w := range want {
			wantSet[w] = true
		}
		for _, g := range got {
			if wantSet[g] {
				tp++
			} else {
				fp++
			}
		}
		gotSet := map[string]bool{}
		for _, g := range got {
			gotSet[g] = true
		}
		for _, w := range want {
			if !gotSet[w] {
				fn++
			}
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%q\n  got  %v\n  want %v", c.title, got, want)
		}
		if c.amb != (len(amb) > 0) {
			t.Errorf("%q: ambiguous=%v want %v (%v)", c.title, len(amb) > 0, c.amb, amb)
		}
	}
	t.Logf("matcher: tp=%d fp=%d fn=%d precision=%.2f recall=%.2f", tp, fp, fn,
		float64(tp)/float64(max(1, tp+fp)), float64(tp)/float64(max(1, tp+fn)))
}

func TestMatchFiling(t *testing.T) {
	d := loadDict(t)
	id, ok := d.MatchFiling(Filing{Exchange: "NSE", Symbol: "ITC", ISIN: ""})
	if !ok {
		t.Fatal("ITC symbol not found")
	}
	in, _ := d.Info(id)
	if in.Symbol != "ITC" {
		t.Fatalf("got %s", in.Symbol)
	}
	if _, ok := d.MatchFiling(Filing{Exchange: "NSE", Symbol: "NOPE", ISIN: "INE000000000"}); ok {
		t.Fatal("unexpected match")
	}
}
