package portfolio

import (
	"encoding/json"
	"testing"
)

// Funds named without an ISIN (Groww MF statement): a row with candidates but no scheme is "review",
// one without candidates "unmatched"; a pick turns a review row into a normal new row.
func TestMarkPreviewFundReviewAndPicks(t *testing.T) {
	raw := `{"version":1,"source":"csv_groww","fileType":"CSV","statementDate":"2026-11-30",
	  "accounts":[{"key":"groww:mf","kind":"mf_folio","provider":"groww","label":"Groww MF","externalRefMasked":null}],
	  "rows":[
	    {"rowId":"r1","accountKey":"groww:mf","assetType":"mf","isin":null,"symbol":null,"name":"Kotak Liquid Direct Growth",
	     "instrumentId":null,"schemeCode":119766,"qty":"2","avgCost":"5500","costTotal":"11000","price":null,"value":"11628.59",
	     "txns":[],"txnsComplete":false,"amc":"Kotak Mahindra Mutual Fund","category":"Liquid","schemeName":"Kotak Liquid Fund","matchScore":1,
	     "candidates":[{"schemeCode":119766,"name":"Kotak Liquid Fund","amc":null,"category":null,"plan":"direct","optionType":"growth","nav":"5814.29","score":1}]},
	    {"rowId":"r2","accountKey":"groww:mf","assetType":"mf","isin":null,"symbol":null,"name":"Motilal Oswal Nasdaq 100 Fund of Fund Direct Growth",
	     "instrumentId":null,"schemeCode":null,"qty":"12","avgCost":"50","costTotal":"600","price":null,"value":"760.2","txns":[],"txnsComplete":false,
	     "candidates":[{"schemeCode":145551,"name":"Motilal Oswal Nasdaq 100 Fund of Fund","amc":null,"category":null,"plan":"regular","optionType":null,"nav":"62.6","score":0.92},
	                   {"schemeCode":145552,"name":"Motilal Oswal Nasdaq 100 Fund of Fund","amc":null,"category":null,"plan":"regular","optionType":null,"nav":"64.5","score":0.92}]},
	    {"rowId":"r3","accountKey":"groww:mf","assetType":"mf","isin":null,"symbol":null,"name":"Imaginary Fund Direct Growth",
	     "instrumentId":null,"schemeCode":null,"qty":"10","avgCost":"30","costTotal":"300","price":null,"value":"320","txns":[],"txnsComplete":false}
	  ],"warnings":[]}`
	var p Preview
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	in := MarkInput{AccountIDs: map[string]int64{}, Holdings: map[PosKey]ExistingPos{}, KnownTxnIDs: map[int64]map[string]bool{}, HoldingNames: map[int64]string{}}
	MarkPreview(&p, in)
	want := map[string]string{"r1": "new", "r2": "review", "r3": "unmatched"}
	for _, r := range p.Rows {
		if r.Status != want[r.RowID] {
			t.Errorf("%s status = %s, want %s", r.RowID, r.Status, want[r.RowID])
		}
	}
	if p.Counts["review"] != 1 || p.Counts["unmatched"] != 1 || p.Counts["new"] != 1 {
		t.Errorf("counts = %v", p.Counts)
	}
	if p.Rows[0].SchemeName == nil || *p.Rows[0].SchemeName != "Kotak Liquid Fund" || len(p.Rows[1].Candidates) != 2 {
		t.Errorf("match fields lost: %+v", p.Rows[0])
	}

	// The fields survive the JSON round trip that stores the marked preview back on import_job.
	b, _ := json.Marshal(p)
	var again Preview
	if err := json.Unmarshal(b, &again); err != nil || len(again.Rows[1].Candidates) != 2 || again.Rows[0].AMC == nil {
		t.Fatalf("round trip: %v %+v", err, again.Rows[1])
	}

	// picks: r2 gets a candidate; r3 a scheme found by search; unknown codes and non-fund rows are ignored
	applied := ApplySchemePicks(&p, map[string]int32{"r2": 145552, "r3": 999999, "rX": 1},
		map[int32]string{145552: "Motilal Oswal Nasdaq 100 Fund of Fund"})
	if len(applied) != 1 || applied[0] != "r2" {
		t.Fatalf("applied = %v", applied)
	}
	MarkPreview(&p, in)
	if r := p.Rows[1]; r.Status != "new" || r.SchemeCode == nil || *r.SchemeCode != 145552 || !r.Picked {
		t.Errorf("picked row = %+v", r)
	}
	if p.Rows[2].Status != "unmatched" {
		t.Errorf("r3 = %s", p.Rows[2].Status)
	}

	// an existing holding of the picked scheme in the same account makes it a re-import (duplicate)
	in.AccountIDs["groww:mf"] = 7
	in.Holdings[PosKey{AccountID: 7, SchemeCode: 145552}] = ExistingPos{HoldingID: 70, Qty: dec("12"), AvgCost: dec("50"), EntryMode: "import"}
	MarkPreview(&p, in)
	if p.Rows[1].Status != "duplicate" {
		t.Errorf("re-import status = %s", p.Rows[1].Status)
	}

	// re-importing the statement without picking again: the held candidate is remembered, so the row is a
	// duplicate and the holding is not listed as missing from the file
	var fresh Preview
	if err := json.Unmarshal([]byte(raw), &fresh); err != nil {
		t.Fatal(err)
	}
	MarkPreview(&fresh, in)
	if r := fresh.Rows[1]; r.Status != "duplicate" || r.SchemeCode == nil || *r.SchemeCode != 145552 || !r.Picked {
		t.Errorf("remembered pick = %+v", r)
	}
	if len(fresh.Missing) != 0 {
		t.Errorf("missing = %+v", fresh.Missing)
	}
}
