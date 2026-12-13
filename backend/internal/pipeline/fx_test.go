package pipeline

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stockscreener/internal/fetch"
	"stockscreener/internal/gateway"
	"stockscreener/internal/model"
	"stockscreener/internal/testhttp"
	"stockscreener/internal/yahoo"
)

func TestECBReplacesOnlyOlderFailedSpotQuotesAndPreservesMonthlyHistory(t *testing.T) {
	cache := t.TempDir()
	chartDir := filepath.Join(cache, "yahoo", "chart")
	if err := os.MkdirAll(chartDir, 0755); err != nil {
		t.Fatal(err)
	}
	chart := func(day string) string {
		var ts int64
		if day != "" {
			d, err := time.Parse(time.DateOnly, day)
			if err != nil {
				t.Fatal(err)
			}
			ts = d.Unix()
		}
		return fmt.Sprintf(`{"chart":{"result":[{"meta":{"regularMarketPrice":7.4,"regularMarketTime":%d,"exchangeTimezoneName":"UTC"},"timestamp":[1704067200],"indicators":{"quote":[{"close":[7.8]}]}}]}}`, ts)
	}
	for currency, date := range map[string]string{"CNY": "2024-11-13", "CAD": "2024-12-13", "EUR": "2024-12-16", "KZT": "2024-11-13", "MXN": ""} {
		if err := os.WriteFile(filepath.Join(chartDir, currency+"=X.json"), []byte(chart(date)), 0644); err != nil {
			t.Fatal(err)
		}
	}
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/JPY=X") {
			fmt.Fprint(w, chart("2024-12-12"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	yc := yahoo.New(fetch.New("", cache, 0))
	requests := 0
	getTable := func(context.Context) (*gateway.ECBRates, error) {
		requests++
		return &gateway.ECBRates{Date: "2024-12-13", PerUSD: map[string]float64{"CNY": 6.68, "EUR": .94, "CAD": 1.4, "JPY": 161, "MXN": 20, "HKD": 7.8}}, nil
	}
	var companies []*model.Company
	for _, currency := range strings.Fields("CNY USD CAD EUR JPY KZT CLP CNY HKD MXN") {
		companies = append(companies, &model.Company{Currency: currency})
	}
	rates, err := loadFXWithReference(t.Context(), yc, companies, 0, getTable)
	if err != nil || requests != 1 {
		t.Fatalf("reference requested %d times, err %v", requests, err)
	}
	if got := rates["CNY"]; got.Price != 6.68 || got.PriceDate != "2024-12-13" || !strings.Contains(got.note, "ECB 2024-12-13") ||
		len(got.Bars) != 1 || got.Bars[0].Close != 7.8 || got.Bars[0].Date != "2024-01-01" {
		t.Fatalf("replacing the spot quote changed its source date or monthly history: %+v", got)
	}
	for _, currency := range []string{"CAD", "EUR", "KZT", "MXN"} {
		if got := rates[currency]; got.Price != 7.4 || !strings.Contains(got.note, "Yahoo 缓存") {
			t.Errorf("replaced an equal/newer, undated or uncovered cached quote: %s %+v", currency, got)
		}
	}
	if got := rates["JPY"]; got.Price != 7.4 || got.PriceDate != "2024-12-12" || got.note != "" {
		t.Fatalf("replaced successful Yahoo quote: %+v", got)
	}
	if got := rates["HKD"]; got.Price != 7.8 || len(got.Bars) != 0 {
		t.Fatalf("missing history must remain missing: %+v", got)
	}
	if got := rates["CLP"]; got.Price != 0 || !strings.Contains(got.note, "缺少可用") {
		t.Fatalf("undisclosed rate must remain missing: %+v", got)
	}
	_, err = loadFXWithReference(t.Context(), yc, []*model.Company{{Currency: "JPY"}, {Currency: "USD"}}, time.Hour, getTable)
	if err != nil || requests != 1 {
		t.Fatalf("a fully covered run requested the ECB table: calls %d, err %v", requests, err)
	}
}
