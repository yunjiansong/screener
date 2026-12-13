package screen

import (
	"encoding/json"
	"strings"
	"testing"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
)

func TestDrawdownThresholdBothMarketPaths(t *testing.T) {
	c, m, now := historyFixture(60)
	cfg := config.Default()
	if cfg.Dislocation.MaxDrawdown != -0.20 || cfg.Dislocation.MaxPercentile != 0.30 {
		t.Fatalf("default drawdown should be 20%% and percentile should stay 30%%: %+v", cfg.Dislocation)
	}
	for _, tc := range []struct {
		price, limit float64
		pass         bool
		rule, value  string
	}{
		{16, -0.20, true, "≤ -20.0%", "-20.0%"}, // 16/20 - 1 is slightly above -0.20
		{16.002, -0.20, false, "≤ -20.0%", "-19.99%"},
		{15, -0.20, true, "≤ -20.0%", "-25.0%"},
		{15, -0.2501, false, "≤ -25.01%", "-25.0%"},
		{15, -0.25, true, "≤ -25.0%", "-25.0%"},
	} {
		cfg.Dislocation.MaxDrawdown = tc.limit
		m.Chart.Price, m.Chart.Bars[len(m.Chart.Bars)-1].Close = tc.price, tc.price
		for _, issue := range []string{"", "缺少资本开支"} {
			c.Years[len(c.Years)-1].DataIssue = issue
			e := Evaluate(c, m, cfg, now)
			if (e.Valuation == nil) != (issue != "") {
				t.Fatalf("wrong valuation path for issue %q", issue)
			}
			var found bool
			for _, ch := range e.Checks {
				if ch.Name == "较5年高点回撤" {
					found = true
					if ch.Pass != tc.pass || ch.Rule != tc.rule || ch.Value != tc.value || ch.Near != tc.pass {
						t.Errorf("price %v, limit %v, issue %q: %+v", tc.price, tc.limit, issue, ch)
					}
				}
			}
			if !found {
				t.Fatalf("no drawdown evidence for issue %q", issue)
			}
		}
	}
}

func TestConfiguredStressAndTargetMultiples(t *testing.T) {
	c, m, now := historyFixture(60)
	r := config.Default().Convexity
	r.TroughMultiple, r.MaxTargetMultiple = 8.5, 14
	r.MinRatio, r.MaxDownside, r.MinUpside = 1.7, -0.235, 0.40
	v, _ := valuation(c, m, r, now)
	// Current P/FCF = 10, historical median = 20. Owner FCF = 110 - 10 - 10.
	approx(t, "stress price", *v.DownsidePrice, 90*8.5/1000*10)
	approx(t, "downside", *v.Downside, -0.235)
	approx(t, "target", *v.Target, 14)
	approx(t, "convexity", *v.Convexity, 0.4/0.235)
	for _, ch := range convexity(v, r) {
		if !ch.Pass {
			t.Errorf("inclusive L3 limit rejected: %+v", ch)
		}
		if strings.HasPrefix(ch.Name, "下行风险") && !strings.Contains(ch.Rule, "× 8.5") {
			t.Errorf("wrong multiple in evidence: %+v", ch)
		}
	}
	data, err := json.Marshal(v)
	if err != nil || !strings.Contains(string(data), `"troughMultiple":8.5`) || !strings.Contains(string(data), `"maxTargetMultiple":14`) {
		t.Fatalf("valuation snapshot missing stress or target multiple: %v", err)
	}
	r.TroughMultiple = 0
	legacy, _ := valuation(c, m, r, now)
	approx(t, "legacy stress multiple", legacy.TroughMultiple, 10)
	approx(t, "legacy stress price", *legacy.DownsidePrice, 9)
}

func TestCustomThresholdsChangeScreenStage(t *testing.T) {
	c, m, now := historyFixture(60)
	for i := range c.Years {
		y := &c.Years[i]
		y.Revenue, y.GrossProfit, y.OpIncome = model.F(1000), model.F(600), model.F(250)
		y.Equity, y.Cash, y.Debt = model.F(800), model.F(500), model.F(100)
	}
	m.Chart.Price, m.Chart.Bars[len(m.Chart.Bars)-1].Close = 16, 16
	cfg := config.Default()
	cfg.Dislocation.MinMarketCapUSD = 0
	cfg.Convexity.MinUpside = 0.25
	checkStage := func(want int) {
		t.Helper()
		e := Evaluate(c, m, cfg, now)
		if e.Stage != want {
			t.Errorf("stage %d, want %d: %+v", e.Stage, want, e.Checks)
		}
	}
	checkStage(3)
	cfg.Convexity.TroughMultiple = 8
	checkStage(2)
	cfg.Dislocation.MaxDrawdown = -0.30
	checkStage(1)
	cfg.Quality.MinFCFMargin = 0.1001
	checkStage(0)
}
