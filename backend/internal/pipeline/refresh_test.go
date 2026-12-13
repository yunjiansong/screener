package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/gateway"
	"stockscreener/internal/model"
	"stockscreener/internal/screen"
	"stockscreener/internal/testhttp"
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
		got, err := gateway.ParseUSDPrice(tc.in)
		if tc.ok && (err != nil || math.Abs(got-tc.want) > 1e-9) {
			t.Errorf("ParseUSDPrice(%q) = (%v, %v), want (%v, nil)", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("ParseUSDPrice(%q) = (%v, nil), want error", tc.in, got)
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
	applySpotPrice(ch, 3.145, now.Format(time.DateOnly))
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
	applySpotPrice(ch2, 3.145, now.Format(time.DateOnly))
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

func mockYahooRateLimit(t *testing.T, nasdaq http.HandlerFunc) {
	t.Helper()
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "api.nasdaq.com" {
			if !strings.HasSuffix(r.URL.Host, ".finance.yahoo.com") {
				t.Errorf("unexpected request %s", r.URL)
			}
			http.Error(w, "Edge: Too Many Requests", http.StatusTooManyRequests)
			return
		}
		nasdaq(w, r)
	})
}

func fixtureTradeDay() time.Time {
	day := time.Now().UTC().AddDate(0, 0, -1)
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, -1)
	}
	return day
}

func TestRefreshPriceKeepsReportedCapOnEmptyResponse(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cache := filepath.Join(cfg.DataDir, "cache")
	day := fixtureTradeDay()
	end := time.Date(day.Year(), day.Month(), 0, 0, 0, 0, 0, time.UTC)
	writeCachedMarketCap(t, cache, "TEST", end.Format(time.DateOnly), 3e9)
	writeCachedChart(t, cache, "TEST", 20, 60, day)
	writeCachedProfile(t, cache, "TEST", "Technology", "Software")
	for _, key := range []string{"chart", "profile"} {
		if err := os.Chtimes(filepath.Join(cache, "yahoo", key, "TEST.json"), time.Now(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "fundamentals-timeseries") {
			t.Errorf("unexpected request %s", r.URL)
		}
		fmt.Fprint(w, `{"timeseries":{"result":[{"meta":{"type":["monthlyMarketCap"]}}]}}`)
	})
	prev := &screen.Evaluation{Company: makeTestCompany("TEST", "USD"), Valuation: &screen.Valuation{Price: 20}}
	e, _, err := RefreshPrice(context.Background(), cfg, prev)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range e.Valuation.Series {
		if strings.HasPrefix(p.Date, end.Format("2006-01")) && p.ReportedCapUSD == 3e9 {
			return
		}
	}
	t.Fatal("missing the previously reported month-end market cap after a price refresh")
}

func TestRefreshPriceNasdaqFallbackOnYahoo429(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	now := fixtureTradeDay()
	writeCachedChart(t, cacheDir, "BRK-B", 20.0, 60, now)
	capDate := time.Date(now.Year(), now.Month()-2, 0, 0, 0, 0, 0, time.UTC)
	writeCachedMarketCap(t, cacheDir, "BRK-B", capDate.Format(time.DateOnly), 2e9)
	writeCachedProfile(t, cacheDir, "BRK-B", "Technology", "Software")

	var gotNasdaqPath string
	mockYahooRateLimit(t, func(w http.ResponseWriter, r *http.Request) {
		gotNasdaqPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":{"symbol":"BRK.B","primaryData":{"lastSalePrice":"$15.00","lastTradeTimestamp":%q}},"status":{"rCode":200}}`, now.Format(time.DateOnly))
	})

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
	if e.Stage != 2 || e.Valuation.Convexity != nil {
		t.Errorf("Stage = %d, want 2 without reported SBC (checks: %+v)", e.Stage, e.Checks)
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
		t.Fatalf("peer hint lost: %+v", e.Hints)
	}
}

func TestRefreshPriceNasdaqFallbackForeignCurrency(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	now := fixtureTradeDay()
	writeCachedChart(t, cacheDir, "PDD", 90.0, 60, now)
	writeCachedChart(t, cacheDir, "CNY=X", 7.2, 60, now)
	writeCachedMarketCap(t, cacheDir, "PDD", now.AddDate(0, -3, 0).Format(time.DateOnly), 1.2e11)
	writeCachedProfile(t, cacheDir, "PDD", "Consumer Cyclical", "Internet Retail")

	mockYahooRateLimit(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":{"symbol":"PDD","primaryData":{"lastSalePrice":"$89.70","lastTradeTimestamp":%q}},"status":{"rCode":200}}`, now.Format(time.DateOnly))
	})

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
	mockYahooRateLimit(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":null,"status":{"rCode":400}}`))
	})

	cfg := config.Default()
	cfg.DataDir = dir
	c := makeTestCompany("ZZZZ", "USD")
	prev := &screen.Evaluation{Company: c, Valuation: &screen.Valuation{Price: 10}}

	_, _, err := RefreshPrice(context.Background(), cfg, prev)
	if err == nil || !strings.Contains(err.Error(), "Nasdaq") {
		t.Fatalf("expected error mentioning Nasdaq fallback failure, got: %v", err)
	}
}

func TestScreenMarketNasdaqFallback(t *testing.T) {
	trade := fixtureTradeDay()
	for _, tc := range []struct {
		name    string
		months  int
		dated   bool
		withCap bool
	}{
		{"spot without history", 0, true, false},
		{"old market cap without corresponding price", 0, true, true},
		{"spot with short history", 5, true, false},
		{"dated quote with cached history and cap", 60, true, true},
		{"undated price retains original chart", 60, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.DataDir = t.TempDir()
			gw := gateway.New(cfg)
			c := makeTestCompany("SAMPLE", "USD")
			cache := gw.CacheDir
			if tc.months > 0 {
				writeCachedChart(t, cache, c.Ticker, 20, tc.months, trade)
			}
			if tc.withCap {
				writeCachedMarketCap(t, cache, c.Ticker, trade.AddDate(0, -3, 0).Format(time.DateOnly), 2e9)
			}
			mockYahooRateLimit(t, func(w http.ResponseWriter, _ *http.Request) {
				date := ""
				if tc.dated {
					date = trade.Format(time.DateOnly)
				}
				fmt.Fprintf(w, `{"data":{"primaryData":{"lastSalePrice":"$15","lastTradeTimestamp":%q}}}`, date)
			})
			m := market(t.Context(), gw, &c, nil, chartAge)
			e := screen.Evaluate(&c, m, cfg, time.Now())
			notes := strings.Join(e.Notes, " ")
			if e.Quote == nil || !strings.Contains(notes, "Yahoo 行情更新失败") || !strings.Contains(notes, "Nasdaq") {
				t.Fatalf("missing quote or source notes: quote=%+v notes=%s", e.Quote, notes)
			}
			if !tc.dated {
				if e.Quote.Price != 20 || e.Quote.Date != "" || !strings.Contains(notes, "沿用 Yahoo 缓存月线") {
					t.Fatalf("undated Nasdaq quote replaced cache: %+v, %s", e.Quote, notes)
				}
				return
			}
			if e.Quote.Date != trade.Format(time.DateOnly) || e.Quote.Price != 15 {
				t.Fatalf("expected the exchange's dated quote: %+v", e.Quote)
			}
			if tc.months < 24 && (e.Valuation != nil || e.Quote.Cap != 0) {
				t.Fatalf("short history invented valuation or market cap: %+v", e)
			}
			if tc.withCap && tc.months >= 24 && (e.Valuation == nil || math.Abs(e.Valuation.MarketCapUSD-1.5e9) > 1e6 || !strings.Contains(notes, "沿用本地历史市值")) {
				t.Fatalf("cached cap not re-priced: %+v notes=%s", e.Valuation, notes)
			}
		})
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

func TestMissingQuarterlyCapexBlocksJDLikePeriod(t *testing.T) {
	c := makeTestCompany("EXAMPLE", "USD")
	c.Years = []model.Year{{End: "2025-12-31", Revenue: model.F(400)}}
	q := map[string][]yahoo.QuarterPoint{}
	for i, date := range []string{"2025-12-31", "2026-03-31", "2026-06-30", "2026-09-30"} {
		for k, v := range map[string]float64{"TotalRevenue": 100, "OperatingCashFlow": 20, "FreeCashFlow": 20, "CurrentDebt": 2 + float64(i), "LongTermDebt": 5, "CashCashEquivalentsAndShortTermInvestments": 100 - 15*float64(i)} {
			q[k] = append(q[k], yahoo.QuarterPoint{End: date, Currency: "USD", Value: v})
		}
	}
	y, err := quarterlyPeriod(&c, q)
	if err != nil || y.DataIssue == "" || !y.CashStress {
		t.Fatalf("expected blocked period and cash stress: %+v %v", y, err)
	}
	c.TTM = []model.Year{*y}
	e := screen.Evaluate(&c, nil, config.Default(), time.Now())
	if e.Valuation != nil || e.Stage != 0 || e.Analysis.Value != nil {
		t.Fatal("dirty input generated a valuation")
	}
	old := model.Year{End: "2026-06-30", TTM: true, Capex: model.F(15), OCF: model.F(28)}
	next := model.Year{End: "2026-09-30", TTM: true, Capex: model.F(15), OCF: model.F(29)}
	guardPeriod(&next, old)
	if next.DataIssue == "" {
		t.Fatal("unchanged capex was accepted")
	}
}

func TestPausedQuarterIsolationAndVerifiedPrecedence(t *testing.T) {
	c := makeTestCompany("ADR", "USD")
	dates := []string{"2025-12-31", "2026-03-31", "2026-06-30", "2026-09-30"}
	c.Years = []model.Year{{End: dates[0], Revenue: model.F(400), FCF: model.F(40), SBC: model.F(8)}}
	c.QuarterFacts = map[string]model.QuarterOverride{dates[0]: {Capex: model.F(3)}}
	q := map[string][]yahoo.QuarterPoint{}
	for i, end := range dates {
		for k, v := range map[string]float64{"TotalRevenue": 100, "OperatingIncome": 5, "OperatingCashFlow": 20, "FreeCashFlow": 20, "CurrentDebt": 2, "LongTermDebt": 8, "CashCashEquivalentsAndShortTermInvestments": 100 - float64(i)*10} {
			q[k] = append(q[k], yahoo.QuarterPoint{End: end, Currency: "USD", Value: v})
		}
	}
	q["CapitalExpenditure"] = []yahoo.QuarterPoint{{End: dates[0], Currency: "USD", Value: -9}}
	overrides := []model.QuarterOverride{{End: dates[1], Capex: model.F(2)}, {End: dates[2], Capex: model.F(0)}}
	y, err := quarterlyPeriod(&c, q, overrides...)
	if err != nil {
		t.Fatal(err)
	}
	c.TTM = []model.Year{*y}
	m := &screen.Market{Profile: &yahoo.Profile{Industry: "Retail"}, Chart: &yahoo.Chart{Price: 25.14, Bars: []yahoo.Bar{{Date: "2026-12-01", Close: 25.14}}}}
	e := screen.Evaluate(&c, m, config.Default(), time.Now())
	if y.DataIssue == "" || e.Valuation != nil || e.Analysis.ReverseDCF != nil || e.CurrentPrice() != 25.14 || e.Industry != "Retail" || e.Latest().NetCashQoQ == nil || *e.Latest().OCF != 80 || *e.Years[0].FCF != 40 || len(e.Analysis.Groups) == 0 {
		t.Fatalf("pause lost context: %+v", e)
	}
	overrides = append(overrides, model.QuarterOverride{End: dates[3], Capex: model.F(4)})
	y, err = quarterlyPeriod(&c, q, overrides...)
	if err != nil || y.DataIssue != "" || *y.Capex != 9 || *y.FCF != 71 {
		t.Fatal(y, err)
	}
	overrides = append(overrides, model.QuarterOverride{End: dates[0], Capex: model.F(6)})
	y, err = quarterlyPeriod(&c, q, overrides...)
	if err != nil || *y.Capex != 12 {
		t.Fatal("manual > SEC > vendor", y, err)
	}
}

func TestQuarterlyPeriodExpandedFieldsAndCacheFallback(t *testing.T) {
	c := makeTestCompany("JDLK", "USD")
	c.Years = []model.Year{{End: "2025-12-31", Revenue: model.F(400), Assets: model.F(500), SBC: model.F(12)}}
	dates := []string{
		"2024-12-31", "2025-03-31", "2025-06-30", "2025-09-30",
		"2025-12-31", "2026-03-31", "2026-06-30", "2026-09-30",
	}
	q := map[string][]yahoo.QuarterPoint{}
	for i, d := range dates {
		rev := 100.0
		if i >= 4 {
			rev = 120.0
		}
		q["TotalRevenue"] = append(q["TotalRevenue"], yahoo.QuarterPoint{End: d, Currency: "USD", Value: rev})
		if i >= 3 {
			// Balance sheet & share count from 5 quarters (2025-09-30 .. 2026-09-30).
			q["TotalAssets"] = append(q["TotalAssets"], yahoo.QuarterPoint{End: d, Currency: "USD", Value: 500 + float64(i)})
			q["OrdinarySharesNumber"] = append(q["OrdinarySharesNumber"], yahoo.QuarterPoint{End: d, Currency: "", Value: 1000 - 10*float64(i)})
			q["DilutedAverageShares"] = append(q["DilutedAverageShares"], yahoo.QuarterPoint{End: d, Currency: "USD", Value: 500 - 5*float64(i)})
		}
		if i >= 4 {
			for k, v := range map[string]float64{
				"GrossProfit":                         40,
				"OperatingIncome":                     20,
				"NetIncome":                           15,
				"OperatingCashFlow":                   25,
				"CapitalExpenditure":                  -5,
				"DepreciationAndAmortization":         4,
				"ResearchAndDevelopment":              6,
				"SellingGeneralAndAdministration":     8,
				"PretaxIncome":                        18,
				"TaxProvision":                        3,
				"CashDividendsPaid":                   -2.5,
				"RepurchaseOfCapitalStock":            -5,
				"IssuanceOfCapitalStock":              1,
				"InterestExpense":                     1,
				"StockholdersEquity":                  300,
				"CurrentAssets":                       200,
				"CurrentLiabilities":                  100,
				"RetainedEarnings":                    150,
				"AccountsReceivable":                  40,
				"Goodwill":                            30,
				"OtherIntangibleAssets":               10,
				"TotalLiabilitiesNetMinorityInterest": 207,
			} {
				q[k] = append(q[k], yahoo.QuarterPoint{End: d, Currency: "USD", Value: v})
			}
		}
	}
	y, err := quarterlyPeriod(&c, q)
	if err != nil {
		t.Fatalf("quarterlyPeriod failed: %v", err)
	}
	if y.PriorRevenue == nil || math.Abs(*y.PriorRevenue-400) > 1e-6 {
		t.Errorf("PriorRevenue = %v, want 400", y.PriorRevenue)
	}
	if y.PriorAssets == nil || math.Abs(*y.PriorAssets-503) > 1e-6 {
		t.Errorf("PriorAssets = %v, want 503", y.PriorAssets)
	}
	if y.Assets == nil || *y.Assets != 507 || y.CurAssets == nil || *y.CurAssets != 200 || y.CurLiab == nil || *y.CurLiab != 100 {
		t.Errorf("balance sheet mapping incomplete: %+v", y)
	}
	if y.DA == nil || *y.DA != 16 || y.RD == nil || *y.RD != 24 || y.SGA == nil || *y.SGA != 32 || y.Pretax == nil || *y.Pretax != 72 || y.Tax == nil || *y.Tax != 12 {
		t.Errorf("flow mapping incomplete: %+v", y)
	}
	if y.Dividends == nil || *y.Dividends != 10 || y.Buyback == nil || *y.Buyback != 20 || y.ShareIssuance == nil || *y.ShareIssuance != 4 {
		t.Errorf("shareholder flows mismatch: div=%v buyback=%v iss=%v", y.Dividends, y.Buyback, y.ShareIssuance)
	}
	if y.ShareComparison == nil || y.ShareComparison.Basis != "outstanding" || y.ShareComparison.Prior != 970 || y.ShareComparison.Current != 930 {
		t.Errorf("ShareComparison = %+v, want outstanding 970 -> 930", y.ShareComparison)
	}
	c.TTM = []model.Year{*y}
	e := screen.Evaluate(&c, nil, config.Default(), time.Now())
	revYoY := e.Analysis.MetricByKey(screen.MetricRevenueYoY, "")
	if revYoY == nil || revYoY.Value == nil || math.Abs(*revYoY.Value-0.20) > 1e-6 || !strings.HasPrefix(revYoY.AsOf, "TTM") {
		t.Errorf("RevenueYoY = %+v, want TTM 0.20", revYoY)
	}
	acc := e.Analysis.MetricByKey(screen.MetricAccrualRatio, "")
	// (NI=60 - OCF=100) / avg(507, 503) = -40 / 505
	if acc == nil || acc.Value == nil || math.Abs(*acc.Value-(-40.0/505.0)) > 1e-6 || !strings.HasPrefix(acc.AsOf, "TTM") {
		t.Errorf("AccrualRatio = %+v, want -40/505", acc)
	}

	// Verify CachedQuarterly falls back from quarterly-v2 to legacy quarterly cache, and carryQuarterFacts preserves SEC FilingCapex.
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	legacyPath := filepath.Join(dir, "cache", "yahoo", "quarterly", "JDLK.json")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyBody := `{"timeseries":{"result":[{"quarterlyTotalRevenue":[{"asOfDate":"2026-09-30","currencyCode":"USD","reportedValue":{"raw":120}}]}]}}`
	if err := os.WriteFile(legacyPath, []byte(legacyBody), 0o644); err != nil {
		t.Fatal(err)
	}
	yc := gateway.New(cfg).Yahoo
	got, err := yc.CachedQuarterly("JDLK", []string{"TotalRevenue"})
	if err != nil || len(got["TotalRevenue"]) != 1 || got["TotalRevenue"][0].Value != 120 {
		t.Fatalf("CachedQuarterly legacy fallback failed: %+v err=%v", got, err)
	}
	v2Path := filepath.Join(dir, "cache", "yahoo", "quarterly-v2", "JDLK.json")
	if err := os.MkdirAll(filepath.Dir(v2Path), 0o755); err != nil {
		t.Fatal(err)
	}
	emptyRevenue := `{"timeseries":{"result":[{"meta":{"type":["quarterlyTotalRevenue"]}},{"quarterlyOperatingCashFlow":[{"asOfDate":"2026-09-30","currencyCode":"USD","reportedValue":{"raw":25}}]}]}}`
	if err := os.WriteFile(v2Path, []byte(emptyRevenue), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = yc.CachedQuarterly("JDLK", []string{"TotalRevenue", "OperatingCashFlow"})
	if err != nil || len(got["TotalRevenue"]) != 1 || got["TotalRevenue"][0].Value != 120 || len(got["OperatingCashFlow"]) != 0 {
		t.Fatalf("metadata-only revenue must use the whole prior response: %+v err=%v", got, err)
	}
	v2Body := `{"timeseries":{"result":[{"quarterlyTotalRevenue":[{"asOfDate":"2026-09-30","currencyCode":"USD","reportedValue":{"raw":125}}]}]}}`
	if err := os.WriteFile(v2Path, []byte(v2Body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = yc.CachedQuarterly("JDLK", []string{"TotalRevenue"})
	if err != nil || len(got["TotalRevenue"]) != 1 || got["TotalRevenue"][0].Value != 125 {
		t.Fatalf("CachedQuarterly v2 priority failed: %+v err=%v", got, err)
	}

	rebuilt := model.Company{Ticker: "JDLK", Currency: "USD"}
	carryQuarterFacts(&rebuilt, model.Year{FilingCapex: []model.QuarterOverride{{End: "2026-09-30", Capex: model.F(7), Source: "sec-6k"}}})
	if rebuilt.QuarterFacts["2026-09-30"].Capex == nil || *rebuilt.QuarterFacts["2026-09-30"].Capex != 7 {
		t.Fatalf("carryQuarterFacts did not preserve FilingCapex: %+v", rebuilt.QuarterFacts)
	}
}

func TestFilingPeriodFallsBackToPriorWindowAndPriorFields(t *testing.T) {
	c := makeTestCompany("FALL", "CNY")
	c.Years = []model.Year{{End: "2025-12-31", Revenue: model.F(400), FCF: model.F(40), SBC: model.F(12), RestrictedCash: model.F(5)}}
	// 5 quarters: 2025-09-30 .. 2026-09-30. Latest quarter (2026-09-30) lacks CapEx,
	// while the prior 4-quarter window ending 2026-06-30 has complete CapEx.
	dates := []string{"2025-09-30", "2025-12-31", "2026-03-31", "2026-06-30", "2026-09-30"}
	q := map[string][]yahoo.QuarterPoint{}
	for _, end := range dates {
		for k, v := range map[string]float64{"TotalRevenue": 100, "OperatingIncome": 10, "OperatingCashFlow": 20} {
			q[k] = append(q[k], yahoo.QuarterPoint{End: end, Currency: "CNY", Value: v})
		}
		if end != "2026-09-30" {
			q["CapitalExpenditure"] = append(q["CapitalExpenditure"], yahoo.QuarterPoint{End: end, Currency: "CNY", Value: -4})
		}
	}
	y, err := filingPeriod(context.Background(), nil, &c, q)
	if err != nil {
		t.Fatalf("filingPeriod failed: %v", err)
	}
	if y.End != "2026-06-30" || y.DataIssue != "" || y.Capex == nil || *y.Capex != 16 {
		t.Fatalf("expected fallback to prior TTM 2026-06-30, got %+v", y)
	}
	if y.SBC == nil || *y.SBC != 12 {
		t.Fatalf("expected SBC fallback to latest FY (12), got %v", y.SBC)
	}
	if y.RestrictedCash == nil || *y.RestrictedCash != 5 {
		t.Fatalf("expected RestrictedCash fallback to latest FY (5), got %v", y.RestrictedCash)
	}
}
