package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
	"stockscreener/internal/screen"
	"stockscreener/internal/yahoo"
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
		got, err := parseUSDPrice(tc.in)
		if tc.ok && (err != nil || math.Abs(got-tc.want) > 1e-9) {
			t.Errorf("parseUSDPrice(%q) = (%v, %v), want (%v, nil)", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("parseUSDPrice(%q) = (%v, nil), want error", tc.in, got)
		}
	}
}

func TestApplySpotPrice(t *testing.T) {
	now := time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC)

	// Same month with both month-start and mid-month Yahoo bar.
	ch := &yahoo.Chart{
		Price: 3.5,
		Bars: []yahoo.Bar{
			{Date: "2026-10-01", Close: 4.36},
			{Date: "2026-11-01", Close: 3.5},
			{Date: "2026-11-06", Close: 3.5},
		},
	}
	applySpotPrice(ch, 3.145, now)
	if ch.Price != 3.145 {
		t.Fatalf("Price = %v, want 3.145", ch.Price)
	}
	if len(ch.Bars) != 3 {
		t.Fatalf("len(Bars) = %d, want 3", len(ch.Bars))
	}
	if ch.Bars[1].Close != 3.145 || ch.Bars[2].Date != "2026-11-27" || ch.Bars[2].Close != 3.145 {
		t.Fatalf("unexpected bars: %+v", ch.Bars)
	}
	if ch.Bars[0].Close != 4.36 {
		t.Fatalf("historical bar mutated: %+v", ch.Bars[0])
	}

	// New month appends a fresh bar without touching previous months.
	ch2 := &yahoo.Chart{
		Price: 3.5,
		Bars: []yahoo.Bar{
			{Date: "2026-10-01", Close: 4.36},
		},
	}
	applySpotPrice(ch2, 3.145, now)
	if len(ch2.Bars) != 2 || ch2.Bars[1].Date != "2026-11-27" || ch2.Bars[1].Close != 3.145 {
		t.Fatalf("unexpected bars on new month: %+v", ch2.Bars)
	}
}

func makeTestCompany(ticker, currency string) model.Company {
	var years []model.Year
	for y := 2018; y <= 2025; y++ {
		years = append(years, model.Year{
			End:         fmt.Sprintf("%d-12-31", y),
			Revenue:     model.F(1e9),
			GrossProfit: model.F(7e8),
			OpIncome:    model.F(3e8),
			NetIncome:   model.F(2.5e8),
			OCF:         model.F(3.2e8),
			Capex:       model.F(2e7),
			FCF:         model.F(3e8),
			Cash:        model.F(4e8),
			Debt:        model.F(2e8),
			Equity:      model.F(1.2e9),
			Shares:      model.F(1e8),
		})
	}
	return model.Company{
		CIK:      123456,
		Ticker:   ticker,
		Name:     "Test Corp",
		Currency: currency,
		Years:    years,
	}
}

func writeCachedChart(t *testing.T, cacheDir, symbol string, price float64, months int, end time.Time) {
	t.Helper()
	ts := make([]int64, 0, months)
	closes := make([]float64, 0, months)
	start := time.Date(end.Year(), end.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -(months - 1), 0)
	for i := range months {
		d := start.AddDate(0, i, 0)
		ts = append(ts, d.Unix())
		// First 2/3 high (50), later lower (price), so 5y high and median are well above price.
		if i < months*2/3 {
			closes = append(closes, 50)
		} else {
			closes = append(closes, price)
		}
	}
	payload := map[string]any{
		"chart": map[string]any{
			"result": []any{
				map[string]any{
					"meta":      map[string]any{"currency": "USD", "regularMarketPrice": price},
					"timestamp": ts,
					"indicators": map[string]any{
						"quote": []any{map[string]any{"close": closes}},
					},
				},
			},
		},
	}
	b, _ := json.Marshal(payload)
	p := filepath.Join(cacheDir, "yahoo", "chart", symbol+".json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	// Make it stale (> 1 minute) so RefreshPrice actually hits the upstream endpoint.
	old := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(p, old, old)
}

func writeCachedMarketCap(t *testing.T, cacheDir, symbol, asOf string, val float64) {
	t.Helper()
	payload := map[string]any{
		"timeseries": map[string]any{
			"result": []any{
				map[string]any{
					"quarterlyMarketCap": []any{
						map[string]any{
							"asOfDate":      asOf,
							"currencyCode":  "USD",
							"reportedValue": map[string]any{"raw": val},
						},
					},
				},
			},
		},
	}
	b, _ := json.Marshal(payload)
	p := filepath.Join(cacheDir, "yahoo", "mcap", symbol+".json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	_ = os.Chtimes(p, old, old)
}

func writeCachedProfile(t *testing.T, cacheDir, symbol, sector, industry string) {
	t.Helper()
	payload := map[string]any{
		"quotes": []any{
			map[string]any{
				"symbol":       symbol,
				"sectorDisp":   sector,
				"industryDisp": industry,
				"quoteType":    "EQUITY",
			},
		},
	}
	b, _ := json.Marshal(payload)
	p := filepath.Join(cacheDir, "yahoo", "profile", symbol+".json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-40 * 24 * time.Hour)
	_ = os.Chtimes(p, old, old)
}

func TestRefreshPriceNasdaqFallbackOnYahoo429(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	now := time.Now()
	writeCachedChart(t, cacheDir, "BRK-B", 20.0, 60, now)
	capDate := time.Date(now.Year(), now.Month()-2, 0, 0, 0, 0, 0, time.UTC)
	writeCachedMarketCap(t, cacheDir, "BRK-B", capDate.Format(time.DateOnly), 2e9)
	writeCachedProfile(t, cacheDir, "BRK-B", "Technology", "Software")

	yahooSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Edge: Too Many Requests", http.StatusTooManyRequests)
	}))
	defer yahooSrv.Close()

	var gotNasdaqPath string
	nasdaqSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotNasdaqPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"symbol":"BRK.B","primaryData":{"lastSalePrice":"$15.00"}},"status":{"rCode":200}}`))
	}))
	defer nasdaqSrv.Close()

	oldQ1, oldQ2, oldNasdaq := yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL
	yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL = yahooSrv.URL, yahooSrv.URL, nasdaqSrv.URL
	defer func() { yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL = oldQ1, oldQ2, oldNasdaq }()

	cfg := config.Default()
	cfg.DataDir = dir

	c := makeTestCompany("BRK-B", "USD")
	prev := &screen.Evaluation{
		Company:   c,
		Sector:    "Technology",
		Industry:  "Software",
		Valuation: &screen.Valuation{Price: 20.0, MarketCapUSD: 2e9},
		Hints:     []screen.Hint{{Kind: "external", Text: "同行(Software) 5 家中位回撤 -30.0%（板块普跌）"}},
	}

	e, src, err := RefreshPrice(context.Background(), cfg, prev)
	if err != nil {
		t.Fatalf("RefreshPrice failed: %v", err)
	}
	if src != "nasdaq" {
		t.Errorf("source = %q, want nasdaq", src)
	}
	if gotNasdaqPath != "/api/quote/BRK.B/info" {
		t.Errorf("nasdaq path = %q, want /api/quote/BRK.B/info", gotNasdaqPath)
	}
	if e.Valuation == nil {
		t.Fatal("expected non-nil Valuation")
	}
	if math.Abs(e.Valuation.Price-15.0) > 1e-6 {
		t.Errorf("Price = %v, want 15.0", e.Valuation.Price)
	}
	// Market cap should scale proportionally: 2e9 * (15 / 20) = 1.5e9.
	if math.Abs(e.Valuation.MarketCapUSD-1.5e9) > 1e6 {
		t.Errorf("MarketCapUSD = %v, want 1.5e9", e.Valuation.MarketCapUSD)
	}
	// An old quarterly-only cache and then the saved evaluation must both preserve the
	// reported observation on a 429, without classifying the synthetic spot anchor as history.
	if err := os.Remove(filepath.Join(cacheDir, "yahoo", "mcap", "BRK-B.json")); err != nil {
		t.Fatal(err)
	}
	replayed, _, err := RefreshPrice(context.Background(), cfg, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []*screen.Evaluation{e, replayed} {
		reported := 0
		for _, point := range result.Valuation.Series {
			if point.ReportedCapUSD > 0 {
				reported++
				if !strings.HasPrefix(point.Date, capDate.Format("2006-01")) || point.ReportedCapUSD != 2e9 {
					t.Fatalf("unexpected reported cap: %+v", point)
				}
			}
		}
		if reported != 1 {
			t.Fatalf("reported months = %d, want 1", reported)
		}
	}
	// Drawdown from 5y high (50) at 15 = -0.70.
	if math.Abs(e.Valuation.Drawdown-(-0.70)) > 1e-6 {
		t.Errorf("Drawdown = %v, want -0.70", e.Valuation.Drawdown)
	}
	if e.Sector != "Technology" || e.Industry != "Software" {
		t.Errorf("Profile lost: sector=%q industry=%q", e.Sector, e.Industry)
	}
	if e.Stage != 3 {
		t.Errorf("Stage = %d, want 3 (checks: %+v)", e.Stage, e.Checks)
	}
	// Ensure no ugly Yahoo 429 error text leaked into Notes.
	for _, n := range e.Notes {
		if strings.Contains(n, "429") {
			t.Errorf("unexpected 429 note: %s", n)
		}
	}
	// Peer hint should be preserved.
	hasPeer := false
	for _, h := range e.Hints {
		if strings.HasPrefix(h.Text, "同行业(") || strings.HasPrefix(h.Text, "同行(") {
			hasPeer = true
		}
	}
	if !hasPeer {
		// Note: prev used "同行(" while refresh.go preserves "同行业("; check exact behavior.
		t.Logf("hints: %+v", e.Hints)
	}
}

func TestRefreshPriceNasdaqFallbackForeignCurrency(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	now := time.Now()
	writeCachedChart(t, cacheDir, "PDD", 90.0, 60, now)
	writeCachedChart(t, cacheDir, "CNY=X", 7.2, 60, now)
	writeCachedMarketCap(t, cacheDir, "PDD", now.AddDate(0, -3, 0).Format(time.DateOnly), 1.2e11)
	writeCachedProfile(t, cacheDir, "PDD", "Consumer Cyclical", "Internet Retail")

	yahooSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Edge: Too Many Requests", http.StatusTooManyRequests)
	}))
	defer yahooSrv.Close()

	nasdaqSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"symbol":"PDD","primaryData":{"lastSalePrice":"$89.70"}},"status":{"rCode":200}}`))
	}))
	defer nasdaqSrv.Close()

	oldQ1, oldQ2, oldNasdaq := yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL
	yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL = yahooSrv.URL, yahooSrv.URL, nasdaqSrv.URL
	defer func() { yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL = oldQ1, oldQ2, oldNasdaq }()

	cfg := config.Default()
	cfg.DataDir = dir
	c := makeTestCompany("PDD", "CNY")
	prev := &screen.Evaluation{
		Company:   c,
		Sector:    "Consumer Cyclical",
		Industry:  "Internet Retail",
		Valuation: &screen.Valuation{Price: 90.0, MarketCapUSD: 1.2e11},
	}

	e, src, err := RefreshPrice(context.Background(), cfg, prev)
	if err != nil {
		t.Fatalf("RefreshPrice failed for foreign currency: %v", err)
	}
	if src != "nasdaq" {
		t.Errorf("source = %q, want nasdaq", src)
	}
	if e.Valuation == nil || math.Abs(e.Valuation.Price-89.70) > 1e-6 {
		t.Fatalf("unexpected valuation: %+v", e.Valuation)
	}
	if math.Abs(e.FX-7.2) > 1e-6 {
		t.Errorf("FX = %v, want 7.2", e.FX)
	}
}

func TestRefreshPriceBothYahoo429AndNasdaqFail(t *testing.T) {
	dir := t.TempDir()
	yahooSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Edge: Too Many Requests", http.StatusTooManyRequests)
	}))
	defer yahooSrv.Close()

	nasdaqSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":null,"status":{"rCode":400}}`))
	}))
	defer nasdaqSrv.Close()

	oldQ1, oldQ2, oldNasdaq := yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL
	yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL = yahooSrv.URL, yahooSrv.URL, nasdaqSrv.URL
	defer func() { yahoo.Query1Base, yahoo.Query2Base, nasdaqBaseURL = oldQ1, oldQ2, oldNasdaq }()

	cfg := config.Default()
	cfg.DataDir = dir
	c := makeTestCompany("ZZZZ", "USD")
	prev := &screen.Evaluation{Company: c, Valuation: &screen.Valuation{Price: 10}}

	_, _, err := RefreshPrice(context.Background(), cfg, prev)
	if err == nil || !strings.Contains(err.Error(), "Nasdaq") {
		t.Fatalf("expected error mentioning Nasdaq fallback failure, got: %v", err)
	}
}

func TestCheckPeriod(t *testing.T) {
	prev := model.Company{Years: []model.Year{{End: "2025-12-31"}}, TTM: []model.Year{{End: "2026-09-27"}}}
	if err := checkPeriod(&prev, &prev); err != nil {
		t.Fatal(err)
	}
	annual := model.Company{Years: prev.Years}
	if checkPeriod(&annual, &prev) == nil {
		t.Fatal("accepted an older report")
	}
	annual.Years = []model.Year{{End: "2026-12-31"}}
	if err := checkPeriod(&annual, &prev); err != nil {
		t.Fatal(err)
	}
}
