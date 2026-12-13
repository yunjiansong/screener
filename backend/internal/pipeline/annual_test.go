package pipeline

import (
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/gateway"
	"stockscreener/internal/screen"
	"stockscreener/internal/sec"
	"stockscreener/internal/testhttp"
)

// Reproduce a dated foreign-issuer refresh without hitting the network or
// writing to the operator's cache. Source documents are optional local fixtures.
func TestRefreshMissingMarketCapFrom20F(t *testing.T) {
	cache := os.Getenv("SEC_SAMPLE_CACHE")
	if cache == "" {
		t.Skip("set SEC_SAMPLE_CACHE to a snapshot containing the FY2025 20-F")
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	gw := gateway.New(cfg)
	for _, name := range []string{"profile/doc-0001104659-26-050727.htm", "yahoo/chart/PDD.json", "yahoo/chart/CNY=X.json", "yahoo/profile/PDD.json"} {
		path := filepath.Join(gw.CacheDir, name)
		raw, err := os.ReadFile(filepath.Join(cache, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cs, err := sec.ParseFacts(filepath.Join(cache, "sec/companyfacts.zip"), []sec.Listing{{CIK: 1737806, Ticker: "PDD"}}, 12)
	if err != nil {
		t.Fatal(err)
	}
	c := cs[1737806]
	if c == nil || len(c.Years) == 0 {
		t.Fatal("issuer absent")
	}
	ch, err := gw.Yahoo.CachedMonthlyChart(c.Ticker)
	if err != nil {
		t.Fatal(err)
	}
	if c.Latest().End != "2025-12-31" || ch.PriceDate != "2026-12-11" {
		t.Skip("test requires the December 2026 cache snapshot")
	}
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Host, "finance.yahoo.com") {
			_, _ = w.Write([]byte(`{"timeseries":{"result":[{"meta":{"type":["monthlyMarketCap"],"symbol":["PDD"]}}]}}`))
			return
		}
		http.NotFound(w, r)
	})
	prev := &screen.Evaluation{Company: *c, Quote: &screen.MarketQuote{Price: ch.Price, Date: ch.PriceDate}}
	before := prev.Company.FilingHash()
	next, _, _, err := RefreshCompanyWith(t.Context(), cfg, gw, prev)
	if err != nil {
		t.Fatal(err)
	}
	if before != prev.Company.FilingHash() || prev.Latest().Capex != nil || prev.Latest().ShareComparison.OrdinaryPerADS != 0 {
		t.Fatal("original snapshot mutated")
	}
	if next.Latest().Debt != nil || next.Quality.NetCashFloor == nil || *next.Quality.NetCashFloor != 205649098000 || next.Quality.NetDebtToFCF != nil {
		t.Fatal("unverified debt was invented")
	}
	v := next.Valuation
	if v == nil || !v.MarketCapEstimated || math.Abs(v.MarketCapUSD-130269244202.24) > 1 || v.Convexity == nil || v.DownsidePrice == nil || v.HistoryMonths < 36 {
		t.Fatalf("valuation not recovered: %v", next.Notes)
	}
	if err := next.Seal(); err != nil {
		t.Fatal(err)
	}
	refreshed, _, err := RefreshPriceWith(t.Context(), cfg, gw, next)
	if err != nil || refreshed.FilingHash != next.FilingHash || !refreshed.Quote.CapEstimated || refreshed.Quote.Cap != v.MarketCapUSD {
		t.Fatalf("price refresh lost a verified ratio: %v", err)
	}
	WithMarketContext(t.Context(), cfg, gw.Yahoo, refreshed)
	if refreshed.Quote.Cap == 0 || !refreshed.Quote.CapEstimated {
		t.Fatal("read model discarded cap")
	}
	// Freeze the evaluation date for an offline replay independent of today's clock.
	fx, err := gw.Yahoo.CachedMonthlyChart("CNY=X")
	if err != nil {
		t.Fatal(err)
	}
	e := screen.Evaluate(&next.Company, &screen.Market{Chart: ch, FX: fx.Bars, FXSpot: fx.Price}, cfg, time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC))
	warnings := 0
	for _, check := range e.Checks {
		if check.Warn {
			warnings++
		}
	}
	if e.Stage != 3 || warnings != 3 {
		t.Fatalf("stage=%d warnings=%d; checks=%v", e.Stage, warnings, e.Checks)
	}
}
