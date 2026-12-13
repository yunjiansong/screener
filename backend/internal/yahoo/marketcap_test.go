package yahoo

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stockscreener/internal/fetch"
	"stockscreener/internal/testhttp"
)

func TestMarketCapRefreshPreservesLastUsableCache(t *testing.T) {
	const empty = `{"timeseries":{"result":[{"meta":{"symbol":["TEST"],"type":["quarterlyMarketCap"]}}],"error":null}}`
	now := time.Now().UTC()
	monthEnd := time.Date(now.Year(), now.Month(), 0, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	body := func(value int) string {
		return fmt.Sprintf(`{"timeseries":{"result":[{"quarterlyMarketCap":[{"currencyCode":"USD","asOfDate":%q,"reportedValue":{"raw":%d}}]}]}}`, monthEnd, value)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "yahoo", "mcap", "TEST.json")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body(120)), 0644); err != nil {
		t.Fatal(err)
	}
	old := now.AddDate(0, 0, -10)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var response string
	var requests int
	testhttp.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		requests++
		fmt.Fprint(w, response)
	})
	client := New(fetch.New("", dir, 0))
	for _, tc := range []struct{ name, raw string }{
		{"metadata only", empty},
		{"history only", strings.Replace(body(121), monthEnd, "2018-12-31", 1)},
		{"wrong symbol", strings.Replace(body(122), `{"quarterlyMarketCap"`, `{"meta":{"symbol":["OTHER"]},"quarterlyMarketCap"`, 1)},
		{"upstream error", strings.Replace(body(123), `"result":`, `"error":{"code":"Unavailable"},"result":`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response = tc.raw
			if _, err := client.MarketCapHistory(t.Context(), "TEST"); err == nil || !strings.Contains(err.Error(), "TEST") {
				t.Fatalf("expected explicit refresh failure for TEST, got %v", err)
			}
			if got, err := client.CachedMarketCaps("TEST"); err != nil || got.Latest == nil || got.Latest.Value != 120 {
				t.Fatalf("invalid response replaced previous cache: %+v, %v", got, err)
			}
			if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(before.ModTime()) {
				t.Fatalf("failed refresh changed cache age: %+v, %v", info, err)
			}
		})
	}
	response = body(135)
	if got, err := client.MarketCapHistory(t.Context(), "TEST"); err != nil || got.Latest == nil || got.Latest.Value != 135 {
		t.Fatalf("valid refresh did not replace expired data: %+v, %v", got, err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != response {
		t.Fatalf("fresh response was not persisted: %q, %v", raw, err)
	}
	hits := requests
	response = empty
	if got, err := client.MarketCapHistory(t.Context(), "TEST"); err != nil || got.Latest == nil || got.Latest.Value != 135 || requests != hits {
		t.Fatalf("fresh valid cache missed: %+v, %v, requests=%d", got, err, requests-hits)
	}
	// A recently written empty cache from an older release must not suppress recovery for a week.
	if err := os.WriteFile(path, []byte(empty), 0644); err != nil {
		t.Fatal(err)
	}
	response = body(135)
	if got, err := client.MarketCapHistory(t.Context(), "TEST"); err != nil || got.Latest == nil || got.Latest.Value != 135 {
		t.Fatalf("failed to repair recent empty cache: %+v, %v", got, err)
	}
}

func TestMarketCapColdStart(t *testing.T) {
	response := `{"timeseries":{"result":[{"meta":{"symbol":["TEST"],"type":["monthlyMarketCap"]}}]}}`
	testhttp.Serve(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, response) })
	dir := t.TempDir()
	client := New(fetch.New("", dir, 0))
	if _, err := client.MarketCapHistory(t.Context(), "TEST"); err == nil {
		t.Fatal("metadata alone cannot establish a market cap")
	}
	if _, err := os.Stat(filepath.Join(dir, "yahoo", "mcap", "TEST.json")); !os.IsNotExist(err) {
		t.Fatalf("metadata-only response cached: %v", err)
	}
	// Old month ends can still inform historical valuation, but never today's price.
	response = `{"timeseries":{"result":[{"meta":{"symbol":["TEST"]},"annualMarketCap":[{"asOfDate":"2018-12-31","currencyCode":"USD","reportedValue":{"raw":100}}]}]}}`
	got, err := client.MarketCapHistory(t.Context(), "TEST")
	if err != nil || got.Latest != nil || got.ByMonth["2018-12"] != 100 {
		t.Fatalf("expected history without a spot anchor: %+v, %v", got, err)
	}
}

func TestParseMarketCaps(t *testing.T) {
	body := []byte(`{"timeseries":{"result":[
	{"quarterlyMarketCap":[
	{"asOfDate":"2024-06-30","currencyCode":"USD","reportedValue":{"raw":140}},
	{"asOfDate":"2024-03-31","currencyCode":"USD","reportedValue":{"raw":130}},
	{"asOfDate":"2024-07-31","currencyCode":"EUR","reportedValue":{"raw":500}}]},
	{"monthlyMarketCap":[null,
	{"asOfDate":"2024-06-30","currencyCode":"USD","reportedValue":{"raw":140}},
	{"asOfDate":"2024-07-31","currencyCode":"USD","reportedValue":{"raw":150}},
	{"asOfDate":"2024-03-31","currencyCode":"USD","reportedValue":{"raw":132}},
	{"asOfDate":"2024-08-20","currencyCode":"USD","reportedValue":{"raw":200}},
	{"asOfDate":"2024-09-31","currencyCode":"USD","reportedValue":{"raw":200}},
	{"asOfDate":"2025-06-30","currencyCode":"USD","reportedValue":{"raw":300}},
	{"asOfDate":"2024-02-29","currencyCode":"USD","reportedValue":{"raw":0}}]},
	{"annualMarketCap":[{"asOfDate":"2021-12-31","currencyCode":"USD","reportedValue":{"raw":100}}]}]}}`)
	now := time.Date(2024, 8, 25, 0, 0, 0, 0, time.UTC)
	got, err := parseMarketCaps(body, "TEST", now)
	want := map[string]float64{"2021-12": 100, "2024-06": 140, "2024-07": 150}
	if err != nil || !maps.Equal(got.ByMonth, want) || got.Latest == nil || *got.Latest != (MarketCap{"2024-06-30", 140}) {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestMarketCapWithOnlyOldHistory(t *testing.T) {
	body := []byte(`{"timeseries":{"result":[{"annualMarketCap":[{"asOfDate":"2018-02-28","currencyCode":"USD","reportedValue":{"raw":100}}]}]}}`)
	caps, err := parseMarketCaps(body, "TEST", time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC))
	if err != nil || caps.Latest != nil || caps.ByMonth["2018-02"] != 100 {
		t.Fatalf("got %+v, err %v", caps, err)
	}
}
