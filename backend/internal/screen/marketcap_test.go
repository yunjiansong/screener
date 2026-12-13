package screen

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
	"stockscreener/internal/yahoo"
)

func TestHistoricalMarketCaps(t *testing.T) {
	now := time.Date(2024, 1, 31, 0, 0, 0, 0, time.UTC)
	c := &model.Company{Currency: "USD"}
	for y := 2012; y <= 2023; y++ {
		c.Years = append(c.Years, model.Year{End: fmt.Sprintf("%d-12-31", y), OCF: model.F(120e6), Capex: model.F(20e6), SBC: model.F(10e6), FCF: model.F(100e6)})
	}
	cfg := config.Default().Convexity
	// Each period has 40, 10, and 10 months respectively. Shares are in millions.
	for _, tc := range []struct {
		name                               string
		shares, rawPrices                  [3]float64 // contemporaneous listed units and prices
		firstClose                         float64    // first period's Yahoo split-adjusted close
		coverage                           int
		oldMedian, median, p10, percentile float64
	}{
		{"buybacks", [3]float64{125, 115, 105}, [3]float64{12, 12, 12}, 12, 60, 12, 15, 12.6, 0},
		{"unchanged", [3]float64{100, 100, 100}, [3]float64{12, 12, 12}, 12, 60, 12, 12, 12, 0},
		{"issuance", [3]float64{75, 85, 95}, [3]float64{12, 12, 12}, 12, 60, 12, 9, 9, 40.0 / 60},
		{"two-for-one split", [3]float64{50, 100, 100}, [3]float64{24, 12, 12}, 12, 60, 12, 12, 12, 0},
		// Before the ratio change each ADS represented twice as many ordinary shares.
		// This feed has not rebased its older ADS quotes.
		{"ADR ratio change", [3]float64{50, 100, 100}, [3]float64{24, 12, 12}, 24, 60, 24, 12, 12, 0},
		{"partial history", [3]float64{125, 115, 105}, [3]float64{12, 12, 12}, 12, 12, 12, 12, 12, 0},
		{"missing history", [3]float64{125, 115, 105}, [3]float64{12, 12, 12}, 12, 0, 12, 12, 12, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Market{Chart: &yahoo.Chart{Price: 10}, MarketCaps: yahoo.MarketCaps{Latest: &yahoo.MarketCap{AsOf: "2024-01-31", Value: 1e9}}}
			reported := map[string]float64{}
			for i := 0; i < 60; i++ {
				d := time.Date(2019, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, i, 0)
				period, close := 0, tc.firstClose
				if i >= 40 {
					period, close = 1+(i-40)/10, 12
				}
				m.Chart.Bars = append(m.Chart.Bars, yahoo.Bar{Date: d.Format(time.DateOnly), Close: close})
				if i < tc.coverage {
					reported[d.Format("2006-01")] = tc.shares[period] * 1e6 * tc.rawPrices[period]
				}
			}
			m.Chart.Bars = append(m.Chart.Bars, yahoo.Bar{Date: "2024-01-01", Close: 10})
			old, _ := valuation(c, m, cfg, now)
			reported["2024-01"] = 2e9 // never include the live point in historical statistics
			m.MarketCaps.ByMonth = reported
			v, notes := valuation(c, m, cfg, now)
			approx(t, "spot", *v.Multiple, 10)
			approx(t, "old median", *old.Median, tc.oldMedian)
			approx(t, "median", *v.Median, tc.median)
			approx(t, "P10", *v.P10, tc.p10)
			approx(t, "percentile", *v.Percentile, tc.percentile)
			approx(t, "upside", *v.Upside, tc.median/10-1)
			if tc.name == "buybacks" && (convexity(old, cfg)[0].Pass || !convexity(v, cfg)[0].Pass) {
				t.Fatal("expected the L3 upside check to cross 40%")
			}
			if v.HistoryMonths != 60 || v.NormFCFUSD != old.NormFCFUSD || *old.Multiple != *v.Multiple {
				t.Fatal("changed sample size, FCF, or spot valuation")
			}
			for i, p := range v.Series[:60] {
				cap := reported[p.Date[:7]]
				if p.ReportedCapUSD != cap {
					t.Fatalf("%s: reported cap %v, want %v", p.Date, p.ReportedCapUSD, cap)
				}
				want := *old.Series[i].Multiple
				if cap > 0 {
					want = cap / 100e6
				}
				approx(t, p.Date, *p.Multiple, want)
			}
			if last := v.Series[60]; last.ReportedCapUSD != 0 || *last.Multiple != 10 {
				t.Fatalf("current point: %+v", last)
			}
			if tc.coverage < 60 && !strings.Contains(strings.Join(notes, " "), fmt.Sprintf("%d 个月按当前市值", 60-tc.coverage)) {
				t.Fatalf("missing coverage note: %v", notes)
			}
			t.Logf("median %.1fx -> %.1fx; upside %.0f%% -> %.0f%%; P10 %.1fx; reported %d/%d", *old.Median, *v.Median, *old.Upside*100, *v.Upside*100, *v.P10, tc.coverage, v.HistoryMonths)
			m.Chart.Bars = m.Chart.Bars[:36]
			short, _ := valuation(c, m, cfg, now)
			if short.HistoryMonths != 35 || short.Median != nil || short.Upside != nil {
				t.Fatal("statistics require 36 historical months")
			}
		})
	}
}

func TestQuoteUsesTradingDayFromPriceSource(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	m := &Market{Chart: &yahoo.Chart{Price: 90, PriceDate: "2026-12-11", Bars: []yahoo.Bar{{Date: "2026-12-01", Close: 90}}}}
	q := QuoteFrom(m, now)
	if q == nil || q.Price != 90 || q.Date != "2026-12-11" || q.Drawdown != nil {
		t.Fatalf("a single dated quote should only establish the spot price: %+v", q)
	}
	m.Daily = &yahoo.Chart{Bars: []yahoo.Bar{{Date: "2026-12-09", Close: 98}, {Date: "2026-12-10", Close: 100}}}
	if q := QuoteFrom(m, now); q.Date != "2026-12-11" || q.Price != 90 || q.SMA != nil {
		t.Fatalf("older daily bar replaced a dated spot: %+v", q)
	}
	m.Chart.PriceDate = "2026-12-08"
	if q := QuoteFrom(m, now); q.Date != "2026-12-10" || q.Price != 100 {
		t.Fatalf("older monthly spot replaced more recent daily history: %+v", q)
	}
}
