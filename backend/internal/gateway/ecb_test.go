package gateway

import (
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stockscreener/internal/fetch"
	"stockscreener/internal/testhttp"
)

const dailyRatesXML = `<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube><Cube time="2024-12-13"><Cube currency="USD" rate="1.082"/><Cube currency="CNY" rate="7.2284"/></Cube></Cube></gesmes:Envelope>`

func TestECBReferenceRatesUseOneDollarAsBase(t *testing.T) {
	now := time.Date(2024, 12, 14, 0, 0, 0, 0, time.UTC)
	got, err := parseECBReferenceRates([]byte(dailyRatesXML), now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Date != "2024-12-13" || got.PerUSD["USD"] != 1 ||
		math.Abs(got.PerUSD["CNY"]-7.2284/1.082) > 1e-12 || math.Abs(got.PerUSD["EUR"]-1/1.082) > 1e-12 {
		t.Fatalf("wrong reference day or currency direction: %+v", got)
	}
	for _, bad := range []string{
		strings.ReplaceAll(dailyRatesXML, "2024-12-13", "2024-12-16"), // future
		strings.ReplaceAll(dailyRatesXML, "2024-12-13", "2024-12-14"), // Saturday
		strings.ReplaceAll(dailyRatesXML, "1.082", "NaN"),
	} {
		if _, err := parseECBReferenceRates([]byte(bad), now); err == nil {
			t.Error("accepted invalid table")
		}
	}
}

func TestECBUnreachableKeepsOriginalCachedPublicationDate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ecb", "eurofxref-daily.xml")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(dailyRatesXML), 0644); err != nil {
		t.Fatal(err)
	}
	expired := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, expired, expired); err != nil {
		t.Fatal(err)
	}
	requests := 0
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Host != "www.ecb.europa.eu" || r.URL.Path != "/stats/eurofxref/eurofxref-daily.xml" {
			t.Errorf("unexpected source %v", r.URL)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	got, err := (&Gateway{Browser: fetch.New("", dir, 0)}).ECBReferenceRates(t.Context())
	if err != nil || got.Date != "2024-12-13" || requests != 1 {
		t.Fatalf("got %+v err %v after %d requests", got, err, requests)
	}
}
