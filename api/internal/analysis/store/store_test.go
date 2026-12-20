package store

import "testing"

func TestINR(t *testing.T) {
	for in, want := range map[float64]string{0: "0", 999: "999", 1000: "1,000", 123456: "1,23,456", 12345678.4: "1,23,45,678", -5000: "-5,000"} {
		if got := inr(in); got != want {
			t.Errorf("inr(%v) = %q, want %q", in, got, want)
		}
	}
	if money(-1980) != "−₹1,980" || money(5451) != "+₹5,451" {
		t.Fatal(money(-1980), money(5451))
	}
}
