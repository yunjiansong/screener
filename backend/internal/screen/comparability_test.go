package screen

import (
	"math"
	"testing"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
)

func TestRevenueYoYNeedsSameFiscalPeriod(t *testing.T) {
	f := model.F
	c := model.Company{Years: []model.Year{
		{End: "2024-12-31", Revenue: f(200)}, {End: "2025-12-31", Revenue: f(100)},
	}, TTM: []model.Year{{TTM: true, End: "2026-06-30", Revenue: f(150)}}}
	e := &Evaluation{Company: c, Quality: &Quality{}}
	if _, ok := FalsifyMetrics(e, 0)["revenueGrowth"]; ok || len(hints(e)) > 1 {
		t.Fatal("treated an unmatched fiscal year as the year-ago TTM")
	}
	e.TTM[0].PriorRevenue = f(120)
	approx(t, "same-quarter YoY", FalsifyMetrics(e, 0)["revenueGrowth"], 0.25)
	e.Years[1].End = "2024-06-30"
	got := cagr(f(100), f(200), "2020-06-30", e.Years[1].End)
	if got == nil || math.Abs(*got-(math.Pow(2, 0.25)-1)) > 0.0001 {
		t.Fatalf("CAGR did not use elapsed years: %v", got)
	}
}

func TestIncompleteRiskScoresStayUnknown(t *testing.T) {
	f := model.F
	y := model.Year{Assets: f(100), Liabilities: f(40), Retained: f(0), CurAssets: f(20), CurLiab: f(10),
		GrossProfit: f(20), Revenue: f(50), NetIncome: f(3), OpIncome: f(5), OCF: f(6), Shares: f(10), Debt: f(0)}
	c := model.Company{Years: []model.Year{y, y}}
	c.Years[0].End, c.Years[1].End = "2024-12-31", "2025-12-31"
	full := piotroski(&c)
	if full == nil || full.Value != 5 || altman(y, 100) == nil {
		t.Fatal("disclosed zero debt or retained earnings should be accepted")
	}
	c.Years[0].Debt = nil
	e := &Evaluation{Company: c, Analysis: &Analysis{FScore: full}}
	if _, ok := FalsifyMetrics(e, 0)["fscore"]; ok || piotroski(&c) != nil {
		t.Fatal("incomplete 9-point F-score used by an alert")
	}
	c.Years[0].Debt, c.Years[1].OCF = f(0), nil
	if piotroski(&c) != nil {
		t.Fatal("no cash flow reported")
	}
	y.Retained = nil
	if altman(y, 100) != nil {
		t.Fatal("missing retained earnings treated as zero")
	}
}

func TestForeignCurrencyWithOnlySpotOrNoFX(t *testing.T) {
	c, m, now := historyFixture(48)
	c.Currency = "CNY"
	m.FXSpot = 7
	v, _ := valuation(c, m, config.Default().Convexity, now)
	if v == nil || v.HistoryMonths != 0 || v.Percentile != nil {
		t.Fatal("a spot rate should allow a current valuation only")
	}
	approx(t, "normalized USD", v.NormFCFUSD, 100.0/7)
	y := &c.Years[len(c.Years)-1]
	y.Assets, y.Liabilities, y.Retained = model.F(100), model.F(40), model.F(10)
	y.CurAssets, y.CurLiab, y.OpIncome, y.Revenue = model.F(30), model.F(20), model.F(5), model.F(80)
	m.FXSpot = 0
	e := Evaluate(c, m, config.Default(), now)
	if e.Analysis.ZScore != nil || e.Valuation != nil || e.Quote == nil {
		t.Fatal("USD market cap combined with foreign balance sheet without FX")
	}
}

func TestFalsifyPriceAndDrawdownUseAvailableQuote(t *testing.T) {
	e := Evaluation{Company: model.Company{Years: []model.Year{{End: "2025-12-31"}}}, Quote: &MarketQuote{Price: 80, High: 100, Drawdown: model.F(-0.2)}}
	m := FalsifyMetrics(&e, 60)
	approx(t, "live price without FCF valuation", m["price"], 60)
	approx(t, "live drawdown", m["drawdown"], -0.4)
	e.Valuation = &Valuation{Price: 50, High5y: 90, FCFYield: model.F(0.1)}
	m = FalsifyMetrics(&e, 0)
	approx(t, "latest quote rather than older valuation", m["price"], 80)
	approx(t, "yield at that quote", m["fcfYield"], 0.0625)
}

func TestFalsifyRepricesHistoricalPercentile(t *testing.T) {
	c, market, now := historyFixture(36)
	v, _ := valuation(c, market, config.Default().Convexity, now)
	e := Evaluation{Company: *c, Valuation: v}
	if v.Percentile == nil || *v.Percentile != 0 {
		t.Fatal("expected initial valuation below history")
	}
	// All 36 completed months have a 20x multiple. The price doubling brings
	// today's 10x multiple up to that same level, including it in the rank.
	m := FalsifyMetrics(&e, 2*v.Price)
	if rank, known := m["percentile"]; !known || rank != 1 {
		t.Fatalf("live percentile = %v (known %t), want 1", rank, known)
	}
	if hits := EvalFalsify([]FalsifyRule{{Metric: "percentile", Op: ">=", Value: 0.9}}, m); len(hits) != 1 {
		t.Fatal("the rule did not fire at the new price")
	}
	// A legacy series may count a provisional bar from the current month
	// as a 36th month. Its stored percentile must not reach judgement rules.
	n := len(v.Series)
	v.Series[n-2].Date = v.Series[n-1].Date[:7] + "-01"
	if _, known := FalsifyMetrics(&e, 2*v.Price)["percentile"]; known {
		t.Fatal("duplicate current month counted as history")
	}
}
