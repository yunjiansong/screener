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

func historyFixture(months int) (*model.Company, *Market, time.Time) {
	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	c := &model.Company{Currency: "USD"}
	for i := 2014; i <= 2025; i++ {
		c.Years = append(c.Years, model.Year{End: fmt.Sprintf("%d-12-31", i), OCF: model.F(110), Capex: model.F(10), FCF: model.F(100), SBC: model.F(10)})
	}
	ch := &yahoo.Chart{Price: 10}
	for i := months; i >= 0; i-- {
		ch.Bars = append(ch.Bars, yahoo.Bar{Date: now.AddDate(0, -i, 0).Format("2006-01-01"), Close: 20})
	}
	ch.Bars[months].Close = 10
	return c, &Market{Chart: ch, MarketCaps: yahoo.MarketCaps{Latest: &yahoo.MarketCap{AsOf: "2026-11-20", Value: 1000}}}, now
}

func BenchmarkValuationHistory(b *testing.B) {
	c, m, now := historyFixture(120)
	cfg := config.Default().Convexity
	b.ReportAllocs()
	for b.Loop() {
		valuation(c, m, cfg, now)
	}
}

func TestLiveMonthNeverCountsAsHistory(t *testing.T) {
	c, m, now := historyFixture(35)
	m.Chart.Bars = append(m.Chart.Bars, yahoo.Bar{Date: "2026-11-20", Close: 10})
	m.MarketCaps.ByMonth = map[string]float64{"2026-11": 100}
	v, _ := valuation(c, m, config.Default().Convexity, now)
	if v.HistoryMonths != 35 || len(v.Series) != 36 || v.OwnerMedian != nil || v.Median != nil || v.Percentile != nil || v.Convexity != nil {
		t.Fatalf("live quote counted toward minimum: months=%d points=%d median=%v", v.HistoryMonths, len(v.Series), v.Median)
	}
	last := v.Series[len(v.Series)-1]
	if last.Date != "2026-11-20" || last.ReportedCapUSD != 0 || last.Multiple == nil || *last.Multiple != *v.Multiple {
		t.Fatalf("live point: %+v", last)
	}
}

func TestNewAnnualReportAffectsSpotImmediately(t *testing.T) {
	c, m, now := historyFixture(48)
	last := &c.Years[len(c.Years)-1]
	last.End = "2026-09-30"
	last.OCF, last.FCF = model.F(40), model.F(30)
	v, _ := valuation(c, m, config.Default().Convexity, now)
	if !v.AnchorCut || v.NormFCFUSD != 30 {
		t.Fatalf("new filing ignored: cut=%v norm=%v", v.AnchorCut, v.NormFCFUSD)
	}
	approx(t, "spot multiple", *v.Multiple, 1000.0/30)
}

func TestLossDoesNotDisplayPreviousPositiveMultiple(t *testing.T) {
	c, m, now := historyFixture(48)
	c.TTM = []model.Year{{TTM: true, End: "2026-09-30", FCF: model.F(-10)}}
	v, _ := valuation(c, m, config.Default().Convexity, now)
	if v.Multiple != nil || v.Series[len(v.Series)-1].Multiple != nil {
		t.Fatal("a negative current FCF retained a positive chart multiple")
	}
}

func TestHistoricalVersionsAndCurrencyAvailability(t *testing.T) {
	c, m, now := historyFixture(48)
	hash := c.FilingHash()
	c.CashHistory = map[string][]model.CashReport{
		"2023-12-31": {{Filed: "2024-02-10", FCF: model.F(100)}},
		"2024-12-31": {{Filed: "2025-05-10", FCF: model.F(100)}, {Filed: "2025-09-15", FCF: model.F(200)}},
		"2025-12-31": {{Filed: "2026-01-25", FCF: model.F(150), Imputed: true}},
	}
	if hash != c.FilingHash() {
		t.Fatal("historical pricing inputs detached current financial analysis")
	}
	v, notes := valuation(c, m, config.Default().Convexity, now)
	for _, p := range v.Series[:len(v.Series)-1] {
		switch {
		case p.Date < "2025-05":
			if p.Multiple != nil {
				t.Fatal("used a future annual filing", p)
			}
		case p.Date < "2025-09":
			approx(t, p.Date, *p.Multiple, 20)
		default:
			approx(t, p.Date, *p.Multiple, 2000.0/150)
		}
		if p.OwnerMultiple != nil {
			t.Fatal("missing SBC counted as zero")
		}
	}
	if !strings.Contains(strings.Join(notes, ""), "10 个月包含估算") {
		t.Fatal(notes)
	}
	if fxAt([]yahoo.Bar{{Date: "2024-02-01", Close: 7}}, "2023-12-31") != 0 {
		t.Fatal("used future FX rate")
	}
}

func TestLatestSingleTTMLossWarning(t *testing.T) {
	c, m, now := historyFixture(48)
	c.TTM = []model.Year{{TTM: true, End: "2026-09-30", FCF: model.F(-10)}}
	e := Evaluate(c, m, config.Default(), now)
	for _, h := range e.Hints {
		if h.Kind == "internal" && strings.Contains(h.Text, "转负") {
			return
		}
	}
	t.Fatalf("latest TTM loss not flagged: %+v", e.Hints)
}
