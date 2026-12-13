package screen

import (
	"math"
	"slices"
	"time"

	"stockscreener/internal/model"
)

func cashFlowRisks(c *model.Company) MetricGroup {
	periods := append(slices.Clone(c.Years), c.TTM...)
	latest := c.Latest()
	qoq := Metric{Key: MetricNetCashQoQ, Name: "净现金环比变化", Format: "pct", AsOf: latest.End, Value: latest.NetCashQoQ, Note: "上一季度净现金须为正，减少超过 10% 标红。"}
	if qoq.Value != nil && *qoq.Value < -0.10 {
		qoq.Tone = "bad"
	}

	// A TTM balance sheet is comparable with the same fiscal quarter, not an intervening fiscal year end.
	comparable := func(ref model.Year, years int) *model.Year {
		t, _ := time.Parse(time.DateOnly, ref.End)
		target := t.AddDate(-years, 0, 0)
		for i := len(periods) - 1; i >= 0; i-- {
			d, err := time.Parse(time.DateOnly, periods[i].End)
			if err == nil && math.Abs(d.Sub(target).Hours()/24) <= 10 {
				return &periods[i]
			}
		}
		return nil
	}
	pair := func(years int, valid func(model.Year) bool) (model.Year, *model.Year) {
		for i := len(periods) - 1; i >= 0; i-- {
			y := periods[i]
			if p := comparable(y, years); p != nil && valid(y) && valid(*p) {
				return y, p
			}
		}
		return latest, nil
	}
	y, p := pair(2, func(y model.Year) bool { return y.Debt != nil })
	debt := Metric{Key: MetricDebt2YGrowth, Name: "有息负债两年增幅", Format: "pct", AsOf: y.End, Note: "同季相隔两年比较。债务至少翻倍且同期利息保障低于 3 倍时标红。"}
	if p != nil && *p.Debt > 0 {
		debt.Value = model.F(*y.Debt / *p.Debt - 1)
		if cover := div(y.OpIncome, positive(y.Interest)); cover != nil && *cover < 3 && *debt.Value >= 1 {
			debt.Tone = "bad"
		}
	}
	y, p = pair(1, func(y model.Year) bool {
		return y.Inventory != nil && y.Payables != nil && y.Revenue != nil && y.GrossProfit != nil && *y.Revenue > *y.GrossProfit
	})
	dio := Metric{Key: MetricDIOYoY, Name: "存货天数同比变化", Format: "days", AsOf: y.End, Note: "期末存货 ÷ 同期十二个月销售成本 × 365，以同季同比观察。"}
	dpo := Metric{Key: MetricDPOYoY, Name: "应付天数同比变化", Format: "days", AsOf: y.End, Note: "期末应付账款 ÷ 同期十二个月销售成本 × 365。存货天数升、应付天数降时标红。"}
	if p != nil {
		cost, old := *y.Revenue-*y.GrossProfit, *p.Revenue-*p.GrossProfit
		dio.Value = model.F(365 * (*y.Inventory/cost - *p.Inventory/old))
		dpo.Value = model.F(365 * (*y.Payables/cost - *p.Payables/old))
		if *dio.Value > 0 && *dpo.Value < 0 {
			dio.Tone, dpo.Tone = "bad", "bad"
		}
	}
	return MetricGroup{Key: GroupCashFlowRisks, Title: "现金流变化预警", Metrics: []Metric{qoq, debt, dio, dpo}}
}
