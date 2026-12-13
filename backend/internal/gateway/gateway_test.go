package gateway

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"

	"stockscreener/internal/testhttp"

	"stockscreener/internal/config"
)

func TestParseUSDPrice(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"$3.145", 3.145, true},
		{"$1,234.56", 1234.56, true},
		{" 42.0 ", 42, true},
		{"N/A", 0, false},
		{"", 0, false},
		{"$0", 0, false},
		{"$-5.00", 0, false},
	}
	for _, tc := range cases {
		got, err := ParseUSDPrice(tc.in)
		if tc.ok && (err != nil || math.Abs(got-tc.want) > 1e-9) {
			t.Errorf("ParseUSDPrice(%q) = (%v, %v), want (%v, nil)", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("ParseUSDPrice(%q) = (%v, nil), want error", tc.in, got)
		}
	}
}

func TestNasdaqPrice(t *testing.T) {
	var gotPath string
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"data":{"primaryData":{"lastSalePrice":"$15.25"}},"status":{"rCode":200}}`))
	})

	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	gw := New(cfg)
	p, err := gw.NasdaqPrice(context.Background(), "BRK-B", time.Minute)
	if err != nil {
		t.Fatalf("NasdaqPrice: %v", err)
	}
	if gotPath != "/api/quote/BRK.B/info" {
		t.Fatalf("path = %q, want /api/quote/BRK.B/info", gotPath)
	}
	if math.Abs(p-15.25) > 1e-9 {
		t.Fatalf("price = %v, want 15.25", p)
	}
}

func TestNasdaqQuoteKeepsPriceAndTradingDateFromTheSameRegularSession(t *testing.T) {
	cases := []struct {
		name, status, primary, secondary string
		want                             NasdaqQuote
	}{
		{"dated Friday close", "Closed", `{"lastSalePrice":"$95.65","lastTradeTimestamp":"Dec 11, 2026"}`, "null", NasdaqQuote{95.65, "2026-12-11"}},
		{"premarket with regular close", "Pre-Market", `{"lastSalePrice":"$99","lastTradeTimestamp":"Dec 14, 2026 6:21 AM ET"}`, `{"lastSalePrice":"$95.65","lastTradeTimestamp":"December 11, 2026 4:00 PM ET"}`, NasdaqQuote{95.65, "2026-12-11"}},
		{"extended quote only", "After-Hours", `{"lastSalePrice":"$99","lastTradeTimestamp":"Dec 11, 2026 7:30 PM ET"}`, "null", NasdaqQuote{99, ""}},
		{"better dated secondary", "Closed", `{"lastSalePrice":"$80","lastTradeTimestamp":"N/A"}`, `{"lastSalePrice":"$81","lastTradeTimestamp":"2026-12-11"}`, NasdaqQuote{81, "2026-12-11"}},
		{"date unreported", "Closed", `{"lastSalePrice":"$95.65","lastTradeTimestamp":"4:00 PM ET"}`, "null", NasdaqQuote{95.65, ""}},
		{"Saturday is no regular session", "Closed", `{"lastSalePrice":"$95.65","lastTradeTimestamp":"Dec 12, 2026"}`, "null", NasdaqQuote{95.65, ""}},
		{"UTC timestamp in regular session", "Closed", `{"lastSalePrice":"$95.65","lastTradeTimestamp":"2026-12-11T21:00:00Z"}`, "null", NasdaqQuote{95.65, "2026-12-11"}},
		{"closed feed still showing extended trade", "Closed", `{"lastSalePrice":"$99","lastTradeTimestamp":"Dec 11, 2026 7:10 PM ET"}`, `{"lastSalePrice":"$95.65","lastTradeTimestamp":"Dec 11, 2026 4:00:01 PM ET"}`, NasdaqQuote{95.65, "2026-12-11"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"data":{"marketStatus":%q,"primaryData":%s,"secondaryData":%s},"status":{"rCode":200}}`, tc.status, tc.primary, tc.secondary)
			got, err := parseNasdaqQuote([]byte(body), "LULU")
			if err != nil || got != tc.want {
				t.Fatalf("quote = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}
