package broker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"prebell/api/internal/portfolio"
)

func testKey(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }

func TestSealerRoundTrip(t *testing.T) {
	s, err := NewSealer(testKey(7))
	if err != nil {
		t.Fatal(err)
	}
	pt := []byte(`{"accessToken":"eyJ.secret"}`)
	ct, err := s.Seal(pt, "user-a")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, []byte("secret")) {
		t.Fatal("ciphertext leaks plaintext")
	}
	ct2, _ := s.Seal(pt, "user-a")
	if bytes.Equal(ct, ct2) {
		t.Fatal("nonce must be random")
	}
	got, err := s.Open(ct, "user-a")
	if err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("open: %v %s", err, got)
	}
	if _, err := s.Open(ct, "user-b"); !errors.Is(err, ErrCiphertext) {
		t.Fatal("token bound to another user must not decrypt")
	}
	other, _ := NewSealer(testKey(9))
	if _, err := other.Open(ct, "user-a"); !errors.Is(err, ErrCiphertext) {
		t.Fatal("wrong key must not decrypt")
	}
	ct[len(ct)-1] ^= 1
	if _, err := s.Open(ct, "user-a"); !errors.Is(err, ErrCiphertext) {
		t.Fatal("tampered ciphertext must fail")
	}
	if _, err := s.Open([]byte{1, 2}, "user-a"); !errors.Is(err, ErrCiphertext) {
		t.Fatal("short ciphertext must fail")
	}
}

func TestNewSealerKeyValidation(t *testing.T) {
	if _, err := NewSealer(""); !errors.Is(err, ErrNoKey) {
		t.Fatal("empty key")
	}
	if _, err := NewSealer(base64.StdEncoding.EncodeToString([]byte("short"))); !errors.Is(err, ErrBadKey) {
		t.Fatal("short key")
	}
	if _, err := NewSealer("not base64!!"); !errors.Is(err, ErrBadKey) {
		t.Fatal("bad base64")
	}
}

const angelResp = `{"status":true,"message":"SUCCESS","errorcode":"","data":{"holdings":[
 {"tradingsymbol":"INFY-EQ","exchange":"NSE","isin":"INE009A01021","t1quantity":2,"quantity":10,"averageprice":1450.5,"ltp":1500.25},
 {"tradingsymbol":"NIFTYBEES-EQ","exchange":"NSE","isin":"INF204KB14I2","t1quantity":0,"quantity":100,"averageprice":250,"ltp":270},
 {"tradingsymbol":"ZEROCO-BE","exchange":"NSE","isin":"INE000Z00000","t1quantity":0,"quantity":0,"averageprice":0,"ltp":0},
 {"tradingsymbol":"UNKNOWN-EQ","exchange":"NSE","isin":"INE999X01010","t1quantity":0,"quantity":3,"averageprice":10,"ltp":12}
],"totalholding":{"totalholdingvalue":1}}}`

func TestParseAngelHoldings(t *testing.T) {
	hs, err := ParseAngelHoldings([]byte(angelResp))
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) != 3 {
		t.Fatalf("zero-qty rows must be skipped, got %d", len(hs))
	}
	if hs[0].Symbol != "INFY" || !hs[0].Qty.Equal(decimal.NewFromInt(12)) || !hs[0].AvgPrice.Equal(decimal.RequireFromString("1450.5")) {
		t.Fatalf("%+v", hs[0])
	}
	if _, err := ParseAngelHoldings([]byte(`{"status":false,"message":"Invalid Token","errorcode":"AG8001","data":null}`)); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("want token expired, got %v", err)
	}
	// legacy getHolding shape: data is an array
	hs, err = ParseAngelHoldings([]byte(`{"status":true,"data":[{"tradingsymbol":"TCS-EQ","isin":"INE467B01029","quantity":"4","t1quantity":"0","averageprice":"3500","ltp":"3600"}]}`))
	if err != nil || len(hs) != 1 || hs[0].Symbol != "TCS" {
		t.Fatalf("array shape: %v %+v", err, hs)
	}
}

// fakeClient stands in for SmartAPI in tests.
type fakeClient struct{ hs []Holding }

func (f fakeClient) Holdings(context.Context, Tokens) ([]Holding, error) { return f.hs, nil }

func TestHoldingsToPreviewWithFakeClient(t *testing.T) {
	hs, _ := ParseAngelHoldings([]byte(angelResp))
	var c HoldingsClient = fakeClient{hs: hs}
	got, err := c.Holdings(context.Background(), Tokens{AccessToken: "x"})
	if err != nil {
		t.Fatal(err)
	}
	infy, bees := int64(1), int64(2)
	lookup := func(isin, sym string) Match {
		switch isin {
		case "INE009A01021":
			return Match{InstrumentID: &infy, Name: "Infosys Ltd"}
		case "INF204KB14I2":
			return Match{InstrumentID: &bees, Name: "Nippon India ETF Nifty 50 BeES"}
		}
		return Match{}
	}
	p := HoldingsToPreview("broker_angel", "angel", "Angel One", got, lookup, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if len(p.Rows) != 3 || p.Accounts[0].Key != "angel:main" || *p.StatementDate != "2026-12-01" {
		t.Fatalf("%+v", p)
	}
	if p.Rows[0].Name != "Infosys Ltd" || !p.Rows[0].Value.Equal(decimal.RequireFromString("18003")) || p.Rows[1].AssetType != "equity" {
		t.Fatalf("row mapping: %+v %+v", p.Rows[0], p.Rows[1])
	}
	// the preview must round-trip through JSON exactly like a file import
	b, _ := json.Marshal(p)
	var back portfolio.Preview
	if err := json.Unmarshal(b, &back); err != nil || len(back.Rows) != 3 {
		t.Fatal("json round trip")
	}
	portfolio.MarkPreview(&back, portfolio.MarkInput{AccountIDs: map[string]int64{}})
	if back.Rows[0].Status != "new" || back.Rows[2].Status != "unmatched" {
		t.Fatalf("marks: %s %s", back.Rows[0].Status, back.Rows[2].Status)
	}
}

func TestAngelClientHTTP(t *testing.T) {
	var gotKey, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey, gotAuth = r.Header.Get("X-PrivateKey"), r.Header.Get("Authorization")
		if r.Method != http.MethodGet {
			t.Errorf("read-only client must only GET, got %s", r.Method)
		}
		_, _ = w.Write([]byte(angelResp))
	}))
	defer srv.Close()
	c := &AngelClient{Cfg: AngelConfig{APIKey: "k", BaseURL: srv.URL}}
	hs, err := c.Holdings(context.Background(), Tokens{AccessToken: "jwt"})
	if err != nil || len(hs) != 3 || gotKey != "k" || gotAuth != "Bearer jwt" {
		t.Fatalf("%v %d %s %s", err, len(hs), gotKey, gotAuth)
	}
	if _, err := (&AngelClient{}).Holdings(context.Background(), Tokens{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatal("unconfigured client must say so")
	}
	if u := (AngelConfig{APIKey: "k"}).AuthURL("st"); u != "https://smartapi.angelone.in/publisher-login?api_key=k&state=st" {
		t.Fatal(u)
	}
}
