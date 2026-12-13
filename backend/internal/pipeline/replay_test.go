package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/fetch"
	"stockscreener/internal/model"
	"stockscreener/internal/screen"
	"stockscreener/internal/sec"
	"stockscreener/internal/yahoo"
)

// TestCachedUniverse exercises the full local SEC archive and every cached
// chart. No writes, provider requests, manual overrides or saved judgements.
func TestCachedUniverse(t *testing.T) {
	cache := os.Getenv("SCREENER_TEST_CACHE")
	if cache == "" {
		t.Skip("set SCREENER_TEST_CACHE to the absolute cache path")
	}
	cfg, err := config.Load("../../config.json")
	if err != nil {
		t.Fatal(err)
	}
	client := fetch.New("", cache, 0)
	listings, err := sec.CachedListings(client, cfg.Exchanges)
	if err != nil {
		t.Fatal(err)
	}
	companies, err := sec.ParseFacts(filepath.Join(cache, "sec/companyfacts.zip"), listings, 12)
	if err != nil {
		t.Fatal(err)
	}
	yc := yahoo.New(client)
	now := time.Now()
	var stages [4]int
	priced, missingCash, missingDebt := 0, 0, 0
	for _, l := range listings {
		c := companies[l.CIK]
		if c == nil || len(c.Years) == 0 {
			continue
		}
		var m *screen.Market
		if ch, err := yc.CachedMonthlyChart(c.Ticker); err == nil {
			m = &screen.Market{Chart: ch}
			m.Profile, _ = yc.CachedProfile(c.Ticker)
			m.MarketCaps, _ = yc.CachedMarketCaps(c.Ticker)
			supplementAnnual(t.Context(), client, c, m, true)
			if c.Currency != "USD" {
				if fx, err := yc.CachedMonthlyChart(c.Currency + "=X"); err == nil {
					m.FX, m.FXSpot = fx.Bars, fx.Price
				}
			}
			if len(c.TTM) == 0 && c.Latest().End < now.AddDate(0, 0, -100).Format(time.DateOnly) {
				if q, err := yc.CachedQuarterly(c.Ticker, quarterTypes); err == nil {
					if y, err := filingPeriod(context.Background(), nil, c, q); err == nil && y.DataIssue == "" {
						c.TTM = []model.Year{*y}
					}
				}
			}
		}
		latest := c.Latest()
		if latest.Cash == nil {
			missingCash++
		}
		if latest.Debt == nil {
			missingDebt++
		}
		e := screen.Evaluate(c, m, cfg, now)
		stages[e.Stage]++
		if err := e.Seal(); err != nil {
			t.Fatal(c.Ticker, err)
		}
		v := e.Valuation
		if v == nil {
			continue
		}
		priced++
		count := 0
		for i, p := range v.Series {
			if i > 0 && v.Series[i-1].Date[:7] >= p.Date[:7] {
				t.Fatalf("%s non-increasing month %s", c.Ticker, p.Date)
			}
			if i == len(v.Series)-1 {
				if p.Price != v.Price || p.ReportedCapUSD != 0 || !sameMultiple(v.Multiple, p.Multiple) {
					t.Fatalf("%s current point differs from spot", c.Ticker)
				}
			} else if p.Multiple != nil {
				count++
			}
		}
		if len(v.Series) == 0 || count != v.HistoryMonths || count < 36 && (v.Percentile != nil || v.Convexity != nil) {
			t.Fatalf("%s invalid history: %d valid, %d counted", c.Ticker, count, v.HistoryMonths)
		}
	}
	if priced == 0 {
		t.Fatal("no companies with cached valuations")
	}
	t.Logf("listings=%d financials=%d priced=%d L1=%d L2=%d L3=%d missingCash=%d missingDebt=%d", len(listings), len(companies), priced, stages[1]+stages[2]+stages[3], stages[2]+stages[3], stages[3], missingCash, missingDebt)
}

func sameMultiple(a, b *float64) bool { return a == b || a != nil && b != nil && *a == *b }
