package portfolio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"prebell/api/internal/auth"
	"prebell/api/internal/importrun"
)

// A Groww mutual-fund holdings statement (no ISINs, only scheme names) goes through the real upload →
// Python parser → preview → commit path: funds are matched to mf_scheme by name, the one the master only
// lists under another plan waits in "review" until picked, and the holdings land with scheme codes in a
// separate "Groww MF" account. Importing the same file again changes nothing.
// Needs the local database with the AMFI master loaded and `uv` (skips otherwise); a throwaway user only.
func TestImportGrowwMFStatement(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the Python import parser")
	}
	if _, err := exec.LookPath("uv"); err != nil {
		t.Skip("uv not installed: ", err)
	}
	pool, s := testServer(t)
	ctx := context.Background()
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from mf_scheme where name in ('Kotak Liquid Fund', 'Parag Parikh Flexi Cap Fund',
	  'UTI Nifty 50 Index Fund', 'Nippon India Small Cap Fund', 'Mirae Asset ELSS Tax Saver Fund', 'ICICI Prudential Gold ETF FOF')
	  and plan = 'direct' and option_type = 'growth'`).Scan(&n); err != nil || n < 6 {
		t.Skip("AMFI scheme master not loaded: ", n, err)
	}

	jobsDir, _ := filepath.Abs("../../../../jobs")
	fixture := filepath.Join(jobsDir, "tests", "fixtures", "groww_mf_holdings.xlsx")
	varDir := t.TempDir()
	old := env
	env = &envDeps{varDir: varDir, runner: importrun.Local{JobsDir: jobsDir, VarDir: varDir}}
	t.Cleanup(func() { env = old })

	user := testUser(t, pool, "mf-import")

	type previewRow struct {
		RowID      string `json:"rowId"`
		Name       string `json:"name"`
		AssetType  string `json:"assetType"`
		SchemeCode *int32 `json:"schemeCode"`
		SchemeName string `json:"schemeName"`
		Status     string `json:"status"`
		Candidates []struct {
			SchemeCode int32 `json:"schemeCode"`
		} `json:"candidates"`
	}
	type job struct {
		ID      int64  `json:"id"`
		Status  string `json:"status"`
		Error   string `json:"error"`
		Preview *struct {
			Accounts []struct {
				Kind  string `json:"kind"`
				Label string `json:"label"`
			} `json:"accounts"`
			Rows []previewRow `json:"rows"`
		} `json:"preview"`
	}
	importFile := func() job {
		t.Helper()
		data, err := os.ReadFile(fixture)
		if err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("source", "csv_groww")
		fw, _ := mw.CreateFormFile("file", "Holdings_Statement_test.xlsx")
		_, _ = fw.Write(data)
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/portfolio/imports", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: user}))
		rec := httptest.NewRecorder()
		s.upload(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
		}
		var up struct {
			ID int64 `json:"id"`
		}
		mustJSON(t, rec, &up)
		deadline := time.Now().Add(2 * time.Minute)
		for {
			var j job
			rec := call(s.getImport, http.MethodGet, user, fmt.Sprint(up.ID), "")
			mustJSON(t, rec, &j)
			if j.Status == "preview_ready" || j.Status == "failed" {
				if j.Status == "failed" {
					t.Fatalf("parse failed: %s", j.Error)
				}
				return j
			}
			if time.Now().After(deadline) {
				t.Fatalf("parser did not finish: %s", j.Status)
			}
			time.Sleep(300 * time.Millisecond)
		}
	}

	j := importFile()
	if len(j.Preview.Accounts) != 1 || j.Preview.Accounts[0].Kind != "mf_folio" || j.Preview.Accounts[0].Label != "Groww MF" {
		t.Fatalf("accounts = %+v", j.Preview.Accounts)
	}
	byName := map[string]previewRow{}
	for _, r := range j.Preview.Rows {
		byName[r.Name] = r
	}
	if len(byName) != 8 {
		t.Fatalf("rows = %d", len(byName))
	}
	for _, name := range []string{"Kotak Liquid Direct Growth", "Parag Parikh Flexi Cap Fund Direct Growth", "UTI Nifty 50 Index Fund Direct Growth",
		"Nippon India Small Cap Fund Direct Growth", "Mirae Asset ELSS Tax Saver Fund Direct Growth", "ICICI Prudential Gold ETF FoF Direct Growth"} {
		r := byName[name]
		if r.Status != "new" || r.SchemeCode == nil || r.AssetType != "mf" || r.SchemeName == "" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if r := byName["Imaginary Bharat Opportunities Fund Direct Growth"]; r.Status != "unmatched" {
		t.Errorf("unknown fund: %+v", r)
	}
	picks := map[string]int32{}
	if r := byName["Motilal Oswal Nasdaq 100 Fund of Fund Direct Growth"]; r.Status == "review" && len(r.Candidates) > 0 {
		picks[r.RowID] = r.Candidates[0].SchemeCode
	} else if r.Status != "new" {
		t.Errorf("Nasdaq FoF: %+v", r)
	}

	commit := func(id int64, picks map[string]int32) commitSummary {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"schemes": picks})
		rec := call(s.commitImport, http.MethodPost, user, fmt.Sprint(id), string(b))
		if rec.Code != http.StatusOK {
			t.Fatalf("commit: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Summary commitSummary `json:"summary"`
		}
		mustJSON(t, rec, &out)
		return out.Summary
	}
	sum := commit(j.ID, picks)
	if sum.HoldingsAdded != 7 || sum.AccountsCreated != 1 || sum.Unmatched != 1 {
		t.Fatalf("first commit = %+v", sum)
	}

	// holdings: 7 funds with scheme codes in one mf_folio account; the merged Parag Parikh folios = 110.5 units
	var funds, accounts int
	if err := pool.QueryRow(ctx, `select count(*), count(distinct h.account_id) from holding h join account a on a.id = h.account_id
	  where h.user_id = $1 and h.scheme_code is not null and a.kind = 'mf_folio' and a.label = 'Groww MF'`, user).Scan(&funds, &accounts); err != nil {
		t.Fatal(err)
	}
	if funds != 7 || accounts != 1 {
		t.Fatalf("funds = %d in %d account(s)", funds, accounts)
	}
	var qtyOK, avgOK bool
	if err := pool.QueryRow(ctx, `select h.qty = 110.5, round(h.avg_cost, 2) = 89.59 from holding h join mf_scheme s on s.scheme_code = h.scheme_code
	  where h.user_id = $1 and s.name = 'Parag Parikh Flexi Cap Fund'`, user).Scan(&qtyOK, &avgOK); err != nil {
		t.Fatal(err)
	}
	if !qtyOK || !avgOK {
		t.Errorf("Parag Parikh qty ok %v, avg NAV ok %v (want 110.5 units @ invested/units 89.59)", qtyOK, avgOK)
	}

	// the Mutual funds endpoint lists them
	var mf holdingsResp
	if code := callJSON(t, s.listMF, user, &mf); code != http.StatusOK || len(mf.Holdings) != 7 {
		t.Fatalf("GET /mf: %d, %d holdings", code, len(mf.Holdings))
	}
	for _, h := range mf.Holdings {
		if h.SchemeCode == nil || h.AccountLabel != "Groww MF" {
			t.Errorf("mf holding %+v", h)
		}
	}

	// importing the same statement again updates nothing and duplicates nothing
	j2 := importFile()
	for _, r := range j2.Preview.Rows {
		if r.SchemeCode != nil && r.Status != "duplicate" {
			t.Errorf("re-import %s: %s", r.Name, r.Status)
		}
	}
	sum = commit(j2.ID, nil) // the fund picked last time is remembered (it is held in the account)
	if sum.HoldingsAdded != 0 || sum.AccountsCreated != 0 || sum.Duplicates != 7 {
		t.Fatalf("second commit = %+v", sum)
	}
	if n := countRows(t, pool, `select count(*) from holding where user_id = $1`, user); n != 7 {
		t.Fatalf("holdings after re-import = %d", n)
	}
}

func callJSON(t *testing.T, h http.HandlerFunc, user uuid.UUID, out any) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/portfolio/x", nil)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, chi.NewRouteContext())
	req = req.WithContext(auth.WithUser(ctx, &auth.User{ID: user}))
	rec := httptest.NewRecorder()
	h(rec, req)
	mustJSON(t, rec, out)
	return rec.Code
}
