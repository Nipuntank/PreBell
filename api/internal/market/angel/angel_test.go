package angel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

const secret = "JBSWY3DPEHPK3PXP" // RFC test-style base32 secret

func TestBatches(t *testing.T) {
	toks := map[string][]string{"BSE": {"99919000"}}
	for i := 0; i < 120; i++ {
		toks["NSE"] = append(toks["NSE"], fmt.Sprint(i))
	}
	b := Batches(toks, 50)
	if len(b) != 3 || len(b[0]["NSE"]) != 50 || len(b[2]["NSE"]) != 20 || len(b[2]["BSE"]) != 1 {
		t.Fatalf("unexpected batches: %d", len(b))
	}
	if Batches(map[string][]string{}, 50) != nil {
		t.Fatal("empty input should give no batches")
	}
}

func TestSplitToken(t *testing.T) {
	if ex, tok := SplitToken("3045"); ex != "NSE" || tok != "3045" {
		t.Fatal(ex, tok)
	}
	if ex, tok := SplitToken("BSE:99919000"); ex != "BSE" || tok != "99919000" {
		t.Fatal(ex, tok)
	}
}

func TestConfigEnabled(t *testing.T) {
	if (Config{APIKey: "k", ClientCode: "c", PIN: "1"}).Enabled() {
		t.Fatal("missing TOTP secret must disable")
	}
	if !(Config{APIKey: "k", ClientCode: "c", PIN: "1", TOTPSecret: secret}).Enabled() {
		t.Fatal("all set must enable")
	}
}

func TestLoginAndQuotes(t *testing.T) {
	now := time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)
	logins, quotes := 0, 0
	expireFirst := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-PrivateKey") != "key" {
			t.Errorf("missing api key header")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case loginPath:
			logins++
			want, _ := totp.GenerateCode(secret, now)
			if body["totp"] != want || body["clientcode"] != "C123" || body["password"] != "1234" {
				w.Write([]byte(`{"status":false,"message":"Invalid totp","errorcode":"AB1050"}`))
				return
			}
			fmt.Fprintf(w, `{"status":true,"data":{"jwtToken":"Bearer jwt-%d","refreshToken":"r","feedToken":"f"}}`, logins)
		case quotePath:
			quotes++
			if expireFirst {
				expireFirst = false
				w.Write([]byte(`{"status":false,"message":"Invalid Token","errorcode":"AG8001","data":null}`))
				return
			}
			if r.Header.Get("Authorization") != "Bearer jwt-2" {
				t.Errorf("auth header = %q", r.Header.Get("Authorization"))
			}
			w.Write([]byte(`{"status":true,"data":{"fetched":[
			  {"exchange":"NSE","tradingSymbol":"SBIN-EQ","symbolToken":"3045","ltp":571.8,"open":568.75,
			   "high":575,"low":567.05,"close":566.5,"netChange":5.3,"percentChange":0.94,"tradeVolume":1003}],
			  "unfetched":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{APIKey: "key", ClientCode: "C123", PIN: "1234", TOTPSecret: secret, BaseURL: srv.URL,
		Now: func() time.Time { return now }})
	qs, err := c.Quotes(context.Background(), map[string][]string{"NSE": {"3045"}})
	if err != nil {
		t.Fatal(err)
	}
	if logins != 2 || quotes != 2 {
		t.Fatalf("logins=%d quotes=%d; want re-login after AG8001", logins, quotes)
	}
	if len(qs) != 1 || qs[0].Symbol != "SBIN-EQ" || qs[0].LTP.String() != "571.8" || qs[0].PrevClose.String() != "566.5" ||
		qs[0].ChangePct.String() != "0.94" || qs[0].Volume != 1003 {
		t.Fatalf("quote = %+v", qs)
	}
}

func TestLoginFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":false,"message":"Invalid totp","errorcode":"AB1050"}`))
	}))
	defer srv.Close()
	c := New(Config{APIKey: "key", ClientCode: "C", PIN: "1", TOTPSecret: secret, BaseURL: srv.URL})
	_, err := c.Quotes(context.Background(), map[string][]string{"NSE": {"1"}})
	if err == nil || errors.Is(err, ErrAuth) {
		t.Fatalf("want non-auth login error, got %v", err)
	}
}
