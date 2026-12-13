package config

import (
	"fmt"
	"math"
)

// Thresholds deliberately excludes credentials, paths, ticker lists and sector policy.
type Thresholds struct {
	Quality     Quality           `json:"quality"`
	Dislocation DislocationLimits `json:"dislocation"`
	Convexity   ConvexityLimits   `json:"convexity"`
}

func (c Config) Thresholds() Thresholds {
	return Thresholds{c.Quality, c.Dislocation.DislocationLimits, c.Convexity.ConvexityLimits}
}

// WithThresholds returns a per-operation copy. A running screen keeps its own settings.
func (c Config) WithThresholds(t Thresholds) Config {
	c.Quality = t.Quality
	c.Dislocation.DislocationLimits = t.Dislocation
	c.Convexity.ConvexityLimits = t.Convexity
	return c
}

func (t Thresholds) Validate() error {
	q, d, c := t.Quality, t.Dislocation, t.Convexity
	for _, r := range []struct {
		name            string
		value, min, max float64
	}{
		{"年报年数", float64(q.MinYears), 1, 12},
		{"财报时效", float64(q.MaxStaleMonths), 1, 120},
		{"近五年正现金流年数", float64(q.MinFCFPositive5), 0, 5},
		{"FCF 利润率", q.MinFCFMargin, -1, 1},
		{"营业利润率", q.MinOpMargin, -1, 1},
		{"收入复合增速", q.MinRevenueCAGR, -1, 10},
		{"净债务偿还周期", q.MaxNetDebtToFCF, 0, 100},
		{"质量分", q.MinScore, 0, 100},
		{"最低市值", d.MinMarketCapUSD, 0, 1e14},
		{"五年高点回撤", d.MaxDrawdown, -1, 0},
		{"历史估值分位", d.MaxPercentile, 0, 1},
		{"FCF 收益率", d.MinFCFYield, 0, 1},
		{"FCF 保持率", d.MinFCFRetention, 0, 10},
		{"收入保持率", d.MinRevenueRetain, 0, 1},
		{"最新 FCF 保持率", d.MinLatestFCF, 0, 10},
		{"凸性", c.MinRatio, 0, 100},
		{"上行空间", c.MinUpside, 0, 10},
		{"压力情景跌幅", c.MaxDownside, -1, 0},
		{"目标估值上限", c.MaxTargetMultiple, 0.1, 1000},
		{"低谷股东 FCF 倍数", c.TroughMultiple, 0.1, 1000},
	} {
		if math.IsNaN(r.value) || r.value < r.min || r.value > r.max {
			return fmt.Errorf("%s超出可设置范围", r.name)
		}
	}
	return nil
}
