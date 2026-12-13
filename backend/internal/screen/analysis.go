package screen

import (
	"math"
	"strings"

	"stockscreener/internal/model"
)

// Professional metrics shown on the detail page to support the human judgement (layer 4).
// They do not affect the screen's stage or score.

// Stable metric and group keys decouple downstream consumers (AI templates, frontend
// cause analysis, metrics cards) from Chinese display labels.
const (
	GroupEarningsQuality   = "earnings_quality"
	GroupCapitalReturn     = "capital_return"
	GroupSolvency          = "solvency"
	GroupShareholderReturn = "shareholder_return"
	GroupEfficiency        = "efficiency"
	GroupCashFlowRisks     = "cashflow_risks"

	MetricFCFToNetIncome            = "fcf_to_net_income"
	MetricAccrualRatio              = "accrual_ratio"
	MetricSBCToRevenue              = "sbc_to_revenue"
	MetricFCFMarginExSBC            = "fcf_margin_ex_sbc"
	MetricCapexToDA                 = "capex_to_da"
	MetricROIC                      = "roic"
	MetricROE                       = "roe"
	MetricGrossMargin               = "gross_margin"
	MetricOpMargin                  = "op_margin"
	MetricRevenueYoY                = "revenue_yoy"
	MetricNetDebtToEBITDA           = "net_debt_to_ebitda"
	MetricInterestCoverage          = "interest_coverage"
	MetricCurrentRatio              = "current_ratio"
	MetricGoodwillIntangiblesAssets = "goodwill_intangibles_to_assets"
	MetricSharesOutstandingYoY      = "shares_outstanding_yoy"
	MetricSharesWeightedYoY         = "shares_weighted_yoy"
	MetricBuybackToSBC              = "buyback_to_sbc"
	MetricDistributionToFCF         = "distribution_to_fcf"
	MetricDividendYield             = "dividend_yield"
	MetricGrossBuybackYield         = "gross_buyback_yield"
	MetricGrossDistributionYield    = "gross_distribution_yield"
	MetricNetBuybackYield           = "net_buyback_yield"
	MetricNetShareholderYield       = "net_shareholder_yield"
	MetricDSO                       = "dso"
	MetricDIO                       = "dio"
	MetricRDToRevenue               = "rd_to_revenue"
	MetricSGAToRevenue              = "sga_to_revenue"
	MetricNetCashQoQ                = "net_cash_qoq"
	MetricDebt2YGrowth              = "debt_2y_growth"
	MetricDIOYoY                    = "dio_yoy"
	MetricDPOYoY                    = "dpo_yoy"
)

type MetricPoint struct {
	End string   `json:"end"`
	TTM bool     `json:"ttm,omitempty"`
	V   *float64 `json:"v"`
}

type Metric struct {
	Key    string        `json:"key,omitempty"`
	Name   string        `json:"name"`
	Value  *float64      `json:"value"`  // latest period that has the item
	AsOf   string        `json:"asOf"`   // that period's end (prefixed "TTM " for TTM)
	Format string        `json:"format"` // pct | x | days | num
	Tone   string        `json:"tone"`   // good | warn | bad | ""
	Note   string        `json:"note"`   // how to read it
	Series []MetricPoint `json:"series"` // fiscal years (last 6) + latest TTM
}

type MetricGroup struct {
	Key     string   `json:"key,omitempty"`
	Title   string   `json:"title"`
	AsOf    string   `json:"asOf,omitempty"`
	Metrics []Metric `json:"metrics"`
}

type ScoreItem struct {
	Name string `json:"name"`
	Pass bool   `json:"pass"`
}

type FScore struct {
	Value  int         `json:"value"`
	Max    int         `json:"max"`
	Items  []ScoreItem `json:"items"`
	Period string      `json:"period"` // "latest vs a year earlier"
}

type ZScore struct {
	Value float64 `json:"value"`
	Zone  string  `json:"zone"` // safe | grey | distress
}

// ReverseDCF solves for the 10-year FCF growth that today's enterprise value implies.
type ReverseDCF struct {
	ImpliedGrowth *float64 `json:"impliedGrowth"`
	Discount      float64  `json:"discount"`
	Terminal      float64  `json:"terminal"`
	Years         int      `json:"years"`
	HistRevenue   *float64 `json:"histRevenue"` // 5-year revenue CAGR, for comparison
	HistFCF       *float64 `json:"histFcf"`     // 5-year FCF CAGR (both ends positive)
	// The solve above prices the operating business (EV = market cap + debt − cash); these
	// show the inputs and the same solve against the market cap, for comparison.
	EVUSD       float64  `json:"evUsd"`
	ByHalfCash  *float64 `json:"byHalfCash,omitempty"`
	ByMarketCap *float64 `json:"byMarketCap,omitempty"`
}

type Analysis struct {
	Groups     []MetricGroup `json:"groups"`
	FScore     *FScore       `json:"fscore"`
	ZScore     *ZScore       `json:"zscore"`
	ReverseDCF *ReverseDCF   `json:"reverseDcf"`
	Value      *ValueInputs  `json:"value,omitempty"`
}

// MetricByKey returns the metric matching key (or fallbackName for older snapshots without keys).
func (a *Analysis) MetricByKey(key, fallbackName string) *Metric {
	if a == nil {
		return nil
	}
	for gi := range a.Groups {
		for mi := range a.Groups[gi].Metrics {
			m := &a.Groups[gi].Metrics[mi]
			if key != "" && m.Key == key {
				return m
			}
			if m.Key == "" && fallbackName != "" && m.Name == fallbackName {
				return m
			}
		}
	}
	return nil
}

func div(a, b *float64) *float64 {
	if a == nil || b == nil || *b == 0 {
		return nil
	}
	return model.F(*a / *b)
}

func sub(a, b *float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	return model.F(*a - *b)
}

func add(a, b *float64) *float64 {
	if a == nil && b == nil {
		return nil
	}
	return model.F(orZero(a) + orZero(b))
}

func orZero(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func positive(p *float64) *float64 {
	if p == nil || *p <= 0 {
		return nil
	}
	return p
}

// tone grades v against thresholds: higher is better unless lowerBetter.
func tone(v *float64, good, bad float64, lowerBetter bool) string {
	if v == nil {
		return ""
	}
	x := *v
	if lowerBetter {
		x, good, bad = -x, -good, -bad
	}
	switch {
	case x >= good:
		return "good"
	case x < bad:
		return "bad"
	default:
		return "warn"
	}
}

func analyze(c *model.Company, v *Valuation, fxLatest float64) *Analysis {
	hist := lastN(c.Years, 6)
	periods := append([]model.Year{}, hist...)
	if len(c.TTM) > 0 {
		periods = append(periods, c.TTM[len(c.TTM)-1])
	}
	latest := c.Latest()

	priors := make([]*model.Year, len(periods))
	for i, y := range periods {
		priors[i] = priorFiscalYear(c, y)
	}
	series := func(f func(y, prev *model.Year) *float64) []MetricPoint {
		out := make([]MetricPoint, len(periods))
		for i := range periods {
			out[i] = MetricPoint{End: periods[i].End, TTM: periods[i].TTM, V: f(&periods[i], priors[i])}
		}
		return out
	}
	metric := func(key, name, format, note string, f func(y, prev *model.Year) *float64, grade func(*float64) string) Metric {
		s := series(f)
		m := Metric{Key: key, Name: name, Format: format, Note: note, Series: s}
		for i := len(s) - 1; i >= 0; i-- {
			if s[i].V != nil {
				m.Value, m.AsOf = s[i].V, s[i].End
				if s[i].TTM {
					m.AsOf = "TTM " + s[i].End
				}
				break
			}
		}
		if grade != nil {
			m.Tone = grade(m.Value)
		}
		return m
	}
	avg := func(a, b *float64) *float64 {
		if a == nil {
			return b
		}
		if b == nil {
			return a
		}
		return model.F((*a + *b) / 2)
	}
	nopat := func(y *model.Year) *float64 {
		if y.OpIncome == nil {
			return nil
		}
		rate := taxRate
		if r := div(y.Tax, y.Pretax); r != nil && *r > 0 && *r < 0.5 {
			rate = *r
		}
		return model.F(*y.OpIncome * (1 - rate))
	}
	ebitda := func(y *model.Year) *float64 {
		if y.OpIncome == nil || y.DA == nil {
			return nil
		}
		return model.F(*y.OpIncome + *y.DA)
	}
	cogs := func(y *model.Year) *float64 { return sub(y.Revenue, y.GrossProfit) }

	a := &Analysis{}
	a.Groups = append(a.Groups, MetricGroup{Key: GroupEarningsQuality, Title: "盈利质量", Metrics: []Metric{
		metric(MetricFCFToNetIncome, "FCF / 净利润", "pct", "净利润转化为自由现金流的比例；长期低于 70% 说明利润现金含金量偏弱或资本开支较重",
			func(y, _ *model.Year) *float64 { return div(y.FCF, positive(y.NetIncome)) },
			func(v *float64) string { return tone(v, 0.9, 0.7, false) }),
		metric(MetricAccrualRatio, "应计比率", "pct", "(净利润 − 经营现金流) ÷ 平均总资产；高于 10% 说明账面利润中应收与应计项目偏多，现金支撑偏弱",
			func(y, p *model.Year) *float64 {
				pa := y.PriorAssets
				if pa == nil && p != nil {
					pa = p.Assets
				}
				return div(sub(y.NetIncome, y.OCF), avg(y.Assets, pa))
			},
			func(v *float64) string { return tone(v, 0.0, 0.1, true) }),
		metric(MetricSBCToRevenue, "股权激励 / 收入", "pct", "当期确认的股权激励费用占收入的比例，用于比较薪酬负担。",
			func(y, _ *model.Year) *float64 { return div(y.SBC, y.Revenue) },
			func(v *float64) string { return tone(v, 0.03, 0.10, true) }),
		metric(MetricFCFMarginExSBC, "扣除 SBC 后 FCF 利润率", "pct", "从自由现金流中扣除当期股权激励费用后占收入的比例。实际交付股份的价值另查权益变动表。",
			func(y, _ *model.Year) *float64 {
				if y.SBC == nil {
					return nil
				}
				return div(sub(y.FCF, y.SBC), y.Revenue)
			},
			func(v *float64) string { return tone(v, 0.10, 0.03, false) }),
		metric(MetricCapexToDA, "资本开支 / 折旧", "x", "< 1x 代表新增投入低于存量折旧（收缩或轻资产维护）；> 2x 代表正处产能扩张期",
			func(y, _ *model.Year) *float64 { return div(y.Capex, y.DA) }, nil),
	}})
	revYoY := metric(MetricRevenueYoY, "收入同比", "pct", "与上年同期同口径相比的营业收入增速",
		revenueGrowth,
		func(v *float64) string { return tone(v, 0.05, -0.03, false) })
	if latest.TTM && latest.Source == "yahoo" && revYoY.AsOf != "" && !strings.HasPrefix(revYoY.AsOf, "TTM") {
		revYoY.Note += "（Yahoo 仅保留近 5 季数据，不足 8 季无法合成上年同期 TTM，此处展示 " + revYoY.AsOf + " 年报同比）"
	}
	a.Groups = append(a.Groups, MetricGroup{Key: GroupCapitalReturn, Title: "资本回报", Metrics: []Metric{
		metric(MetricROIC, "ROIC", "pct", "税后经营利润 ÷ 投入资本；衡量主业运用资本创造回报的效率，长期高于 15% 通常对应较强竞争壁垒",
			func(y, _ *model.Year) *float64 {
				ic := sub(add(y.Debt, y.Equity), y.Cash)
				if ic != nil && *ic <= 0 {
					ic = add(y.Debt, y.Equity)
				}
				return div(nopat(y), positive(ic))
			},
			func(v *float64) string { return tone(v, 0.15, 0.08, false) }),
		metric(MetricROE, "ROE", "pct", "净利润 ÷ 股东权益；需结合负债率看待，高财务杠杆或大额回购缩减净资产均会推高 ROE",
			func(y, _ *model.Year) *float64 { return div(y.NetIncome, positive(y.Equity)) },
			func(v *float64) string { return tone(v, 0.15, 0.08, false) }),
		metric(MetricGrossMargin, "毛利率", "pct", "反映产品定价权与直接成本控制能力；连续下行时需排查价格战或成本转嫁受阻",
			func(y, _ *model.Year) *float64 { return div(y.GrossProfit, y.Revenue) }, nil),
		metric(MetricOpMargin, "营业利润率", "pct", "主营业务核心盈利水平；走弱时需区分阶段性战略投入与费用率失控",
			func(y, _ *model.Year) *float64 { return div(y.OpIncome, y.Revenue) }, nil),
		revYoY,
	}})
	a.Groups = append(a.Groups, MetricGroup{Key: GroupSolvency, Title: "偿债能力", Metrics: []Metric{
		metric(MetricNetDebtToEBITDA, "净债务 / EBITDA", "x", "按当前经营现金盈利偿还净有息负债所需年数；< 1x 稳健，> 3x 偿债压力偏高，负值代表持有净现金",
			func(y, _ *model.Year) *float64 { return div(sub(y.Debt, y.Cash), positive(ebitda(y))) },
			func(v *float64) string { return tone(v, 1, 3, true) }),
		metric(MetricInterestCoverage, "利息保障倍数", "x", "营业利润对利息支出的覆盖倍数；低于 3x 说明盈利缓冲较薄，抗周期波动能力偏弱",
			func(y, _ *model.Year) *float64 { return div(y.OpIncome, positive(y.Interest)) },
			func(v *float64) string { return tone(v, 8, 3, false) }),
		metric(MetricCurrentRatio, "流动比率", "x", "流动资产 ÷ 流动负债；衡量一年内短期债务的变现覆盖能力，< 1x 需关注短期流动性",
			func(y, _ *model.Year) *float64 { return div(y.CurAssets, positive(y.CurLiab)) },
			func(v *float64) string { return tone(v, 1.5, 1, false) }),
		metric(MetricGoodwillIntangiblesAssets, "商誉与无形资产 / 总资产", "pct", "历史外延并购积累的溢价资产占比；高于 40% 时需留意业绩不及预期引发的商誉减值风险",
			func(y, _ *model.Year) *float64 { return div(add(y.Goodwill, y.Intangibles), positive(y.Assets)) },
			func(v *float64) string { return tone(v, 0.2, 0.4, true) }),
	}})
	shareholder := MetricGroup{Key: GroupShareholderReturn, Title: "股东回报与稀释", AsOf: latestLabel(c)}
	// Show the current period, falling back to the latest disclosed annual report when TTM omits an item.
	addHistory := func(key, name, format, note string, value func(*model.Year) *float64) {
		m := metric(key, name, format, note, func(y, _ *model.Year) *float64 { return value(y) }, nil)
		if key == MetricSharesWeightedYoY && shareChange(&latest, false) != nil {
			// Latest period already has exact period-end shares; do not fall back to an older weighted proxy.
			m.Value, m.AsOf = nil, latestLabel(c)
		} else if cur := value(&latest); cur != nil {
			m.Value, m.AsOf = cur, latestLabel(c)
		} else if m.Value == nil {
			m.AsOf = latestLabel(c)
		}
		shareholder.Metrics = append(shareholder.Metrics, m)
	}
	outPeriod := &latest
	if shareChange(&latest, false) == nil {
		for i := len(periods) - 1; i >= 0; i-- {
			if shareChange(&periods[i], false) != nil {
				outPeriod = &periods[i]
				break
			}
		}
	}
	shareNote := "负值表示期末在外股数同比净减少。员工授股、换股并购等都会改变股数，来源需查股东权益变动表。"
	if p := outPeriod.ShareComparison; p != nil && p.Basis == "outstanding" && p.Current >= p.Prior && positive(outPeriod.Buyback) != nil {
		shareNote = "本期有现金回购，期末在外股数仍未减少。" + shareNote
	}
	addHistory(MetricSharesOutstandingYoY, "期末在外股数同比", "pct", shareNote,
		func(y *model.Year) *float64 { return shareChange(y, false) })
	addHistory(MetricSharesWeightedYoY, "加权平均股数同比（近似）", "pct", "缺少可比期末股数时，比较同一财报中两个财年或两个单季的加权平均股数。优先用基本股数，其次用稀释股数。",
		func(y *model.Year) *float64 { return shareChange(y, true) })
	addHistory(MetricBuybackToSBC, "现金回购 / 股权激励费用", "x", "比较回购支出与当期确认的薪酬费用。判断稀释程度需要实际交付的股份数量。",
		func(y *model.Year) *float64 { return div(cashAmount(y.Buyback), positive(y.SBC)) })
	addHistory(MetricDistributionToFCF, "回购 + 分红 / FCF", "pct", "同期现金回购与分红支出合计占自由现金流的比例。",
		func(y *model.Year) *float64 { return div(grossDistribution(y), positive(y.FCF)) })

	var capLocal *float64
	if v != nil && !v.MarketCapEstimated && v.MarketCapUSD > 0 && fxLatest > 0 {
		capLocal = model.F(v.MarketCapUSD * fxLatest)
	}
	netPayout := func(y *model.Year, withDiv bool) (*float64, string) {
		b, iss := cashAmount(y.Buyback), cashAmount(y.ShareIssuance)
		g := b
		if withDiv {
			g = grossDistribution(y)
		}
		scope := ""
		if iss == nil && y.CommonStockCash != nil {
			b, iss = cashAmount(&y.CommonStockCash.Repurchases), cashAmount(&y.CommonStockCash.Proceeds)
			g = b
			if withDiv {
				g = cashTotal(b, cashAmount(y.CommonStockCash.Dividends))
			}
			scope = "按普通股专项披露计算。"
		}
		if g == nil || iss == nil {
			if iss == nil {
				scope = "本期缺少可核对的发行收现金额。"
			}
			return nil, scope
		}
		return sub(g, iss), scope
	}
	addYield := func(key, name, baseNote string, eval func(*model.Year) (*float64, string)) {
		cash, scope := eval(&latest)
		asOf := latestLabel(c)
		fallbackNote := ""
		if cash == nil && latest.TTM && len(c.Years) > 0 {
			fy := &c.Years[len(c.Years)-1]
			if fyCash, fyScope := eval(fy); fyCash != nil {
				cash, scope, asOf = fyCash, fyScope, fy.End
				fallbackNote = "（最新值基于 " + fy.End + " 年报现金流 ÷ 当前市值，季报未披露该项）"
			}
		}
		note := baseNote
		if scope != "" && (cash != nil || strings.Contains(scope, "缺少")) {
			if fallbackNote == "" && !strings.HasPrefix(scope, "本期") {
				scope = "本期" + scope
			}
			note += scope
		}
		note += fallbackNote
		if capLocal == nil {
			note += "当前缺少可核对的公司市值或汇率。"
		}
		shareholder.Metrics = append(shareholder.Metrics, Metric{Key: key, Name: name, Format: "pct",
			Note: note, AsOf: asOf, Value: div(cash, capLocal)})
	}
	addYield(MetricDividendYield, "分红收益率", "同期现金分红 ÷ 当前公司市值。",
		func(y *model.Year) (*float64, string) { return cashAmount(y.Dividends), "" })
	addYield(MetricGrossBuybackYield, "毛回购收益率", "同期现金回购支出 ÷ 当前公司市值。持股比例的变化见期末股数同比。",
		func(y *model.Year) (*float64, string) { return cashAmount(y.Buyback), "" })
	addYield(MetricGrossDistributionYield, "毛现金分配收益率", "同期现金回购与分红合计 ÷ 当前公司市值。回购现金付给卖出股份的股东。",
		func(y *model.Year) (*float64, string) { return grossDistribution(y), "" })
	addYield(MetricNetBuybackYield, "净回购收益率（现金口径）", "（回购支出 − 发行股票收现）÷ 当前公司市值。负值表示发行收现超过回购支出。",
		func(y *model.Year) (*float64, string) { return netPayout(y, false) })
	addYield(MetricNetShareholderYield, "净股东收益率（现金口径）", "（回购支出 + 分红 − 发行股票收现）÷ 当前公司市值。非现金授股与换股并购的影响体现在股数中。",
		func(y *model.Year) (*float64, string) { return netPayout(y, true) })
	a.Groups = append(a.Groups, shareholder)
	a.Groups = append(a.Groups, MetricGroup{Key: GroupEfficiency, Title: "营运效率", Metrics: []Metric{
		metric(MetricDSO, "应收账款周转天数", "days", "下游客户平均回款天数；周转显著放慢时，需留意是否通过放宽信用账期维持收入增长",
			func(y, _ *model.Year) *float64 {
				d := div(y.Receivables, positive(y.Revenue))
				if d == nil {
					return nil
				}
				return model.F(*d * 365)
			}, nil),
		metric(MetricDIO, "存货周转天数", "days", "存货平均消化周期；天数持续拉长通常反映终端销售放缓或库存积压",
			func(y, _ *model.Year) *float64 {
				d := div(y.Inventory, positive(cogs(y)))
				if d == nil {
					return nil
				}
				return model.F(*d * 365)
			}, nil),
		metric(MetricRDToRevenue, "研发 / 收入", "pct", "研发投入占营业收入比重，反映产品迭代与技术壁垒投入强度",
			func(y, _ *model.Year) *float64 { return div(y.RD, y.Revenue) }, nil),
		metric(MetricSGAToRevenue, "销售及管理费用 / 收入", "pct", "期间费用占收入比重；费用率上升而收入停滞，通常表明获客成本上升或规模效应减弱",
			func(y, _ *model.Year) *float64 { return div(y.SGA, y.Revenue) }, nil),
	}})

	a.Groups = append(a.Groups, cashFlowRisks(c))
	a.FScore = piotroski(c)
	if v != nil && v.MarketCapUSD > 0 {
		a.ZScore = altman(latest, v.MarketCapUSD*fxLatest)
		a.ReverseDCF = reverseDCF(c, v, fxLatest)
		a.Value = valueInputs(c, v, fxLatest, a.ReverseDCF)
	}
	return a
}

// Zero is a disclosed amount. Missing or sign-inconsistent cash flows stay unknown.
func cashAmount(p *float64) *float64 {
	if p == nil || *p < 0 {
		return nil
	}
	return p
}

func grossDistribution(y *model.Year) *float64 {
	return cashTotal(cashAmount(y.Buyback), cashAmount(y.Dividends))
}

func cashTotal(b, d *float64) *float64 {
	if b == nil || d == nil {
		return nil
	}
	return model.F(*b + *d)
}

func shareChange(y *model.Year, weighted bool) *float64 {
	p := y.ShareComparison
	if p == nil || p.Current <= 0 || p.Prior <= 0 {
		return nil
	}
	if (weighted && (p.Basis == "basicAverage" || p.Basis == "dilutedAverage")) || (!weighted && p.Basis == "outstanding") {
		return model.F(p.Current/p.Prior - 1)
	}
	return nil
}

// piotroski: nine binary tests of profitability, leverage/liquidity and efficiency,
// comparing the latest 12 months with the 12 months a year earlier.
func piotroski(c *model.Company) *FScore {
	var cur model.Year
	period := ""
	switch {
	case len(c.TTM) >= 2 && c.Latest().DataIssue == "":
		cur = c.TTM[len(c.TTM)-1]
		period = "TTM " + cur.End + " 对比一年前"
	case len(c.Years) >= 2:
		cur = c.Years[len(c.Years)-1]
		period = "财年 " + cur.End + " 对比上一财年"
	default:
		return nil
	}
	// All nine signals feed absolute cutoffs in the UI and alerts. Missing inputs
	// must not count as failed signals (or as zero debt).
	prior := priorFiscalYear(c, cur)
	if cur.OCF == nil || prior == nil {
		return nil
	}
	prev := *prior
	for _, y := range []model.Year{prev, cur} {
		if positive(y.Assets) == nil || y.NetIncome == nil || y.Debt == nil || y.CurAssets == nil ||
			positive(y.CurLiab) == nil || positive(y.Shares) == nil || y.GrossProfit == nil || positive(y.Revenue) == nil {
			return nil
		}
	}
	roa := func(y model.Year) float64 { return *y.NetIncome / *y.Assets }
	lev := func(y model.Year) float64 { return *y.Debt / *y.Assets }
	cr := func(y model.Year) float64 { return *y.CurAssets / *y.CurLiab }
	gm := func(y model.Year) float64 { return *y.GrossProfit / *y.Revenue }
	turn := func(y model.Year) float64 { return *y.Revenue / *y.Assets }
	items := []ScoreItem{
		{"净利润为正", *cur.NetIncome > 0},
		{"经营现金流为正", *cur.OCF > 0},
		{"ROA 提高", roa(cur) > roa(prev)},
		{"经营现金流 > 净利润", *cur.OCF > *cur.NetIncome},
		{"杠杆下降", lev(cur) <= lev(prev)},
		{"流动比率提高", cr(cur) > cr(prev)},
		{"加权平均股数增幅 ≤ 0.5%", *cur.Shares <= *prev.Shares*1.005},
		{"毛利率提高", gm(cur) > gm(prev)},
		{"资产周转率提高", turn(cur) > turn(prev)},
	}
	f := &FScore{Max: 9, Items: items, Period: period}
	for _, it := range items {
		if it.Pass {
			f.Value++
		}
	}
	return f
}

// altman: the original public-manufacturer Z-score; for asset-light businesses it is only a
// rough distress screen.
func altman(y model.Year, marketCap float64) *ZScore {
	if y.Assets == nil || *y.Assets <= 0 || y.Liabilities == nil || *y.Liabilities <= 0 || y.CurAssets == nil || y.CurLiab == nil ||
		y.OpIncome == nil || y.Revenue == nil || y.Retained == nil || marketCap <= 0 {
		return nil
	}
	ta := *y.Assets
	z := 1.2*(*y.CurAssets-*y.CurLiab)/ta + 1.4**y.Retained/ta + 3.3**y.OpIncome/ta +
		0.6*marketCap / *y.Liabilities + 1.0**y.Revenue/ta
	zone := "grey"
	switch {
	case z > 2.99:
		zone = "safe"
	case z < 1.81:
		zone = "distress"
	}
	return &ZScore{Value: z, Zone: zone}
}

const (
	dcfDiscount = 0.10
	dcfTerminal = 0.03
	dcfYears    = 10
)

// reverseDCF finds g such that the present value of normalized FCF growing at g for ten
// years, plus a terminal value growing at 3%, equals today's enterprise value at a 10% discount rate.
func reverseDCF(c *model.Company, v *Valuation, fx float64) *ReverseDCF {
	if v.NormFCFUSD <= 0 {
		return nil
	}
	ev := v.MarketCapUSD - v.CashCredit

	pv := func(g float64) float64 {
		total, f := 0.0, v.NormFCFUSD
		for t := 1; t <= dcfYears; t++ {
			f *= 1 + g
			total += f / math.Pow(1+dcfDiscount, float64(t))
		}
		tv := f * (1 + dcfTerminal) / (dcfDiscount - dcfTerminal)
		return total + tv/math.Pow(1+dcfDiscount, dcfYears)
	}
	solve := func(target float64) *float64 {
		lo, hi := -0.5, 1.0
		if pv(lo) > target || pv(hi) < target {
			return nil
		}
		for range 60 {
			mid := (lo + hi) / 2
			if pv(mid) < target {
				lo = mid
			} else {
				hi = mid
			}
		}
		return model.F((lo + hi) / 2)
	}
	g := solve(ev)
	byCap := solve(v.MarketCapUSD)
	if g == nil && byCap == nil {
		return nil
	}
	r := &ReverseDCF{ImpliedGrowth: g, Discount: dcfDiscount, Terminal: dcfTerminal, Years: dcfYears, EVUSD: ev}
	r.ByMarketCap = byCap
	latest := c.Latest()
	if latest.Cash != nil && latest.Debt != nil && latest.Revenue != nil && fx > 0 {
		restricted := orZero(latest.RestrictedCash)
		if latest.Source == "yahoo" {
			restricted = 0
		}
		net := (math.Max(0, *latest.Cash-v.ReserveRate**latest.Revenue-restricted-orZero(latest.Minority)) - *latest.Debt) / fx
		r.ByHalfCash = solve(v.MarketCapUSD - math.Min(0, net) - .5*math.Max(0, net))
	}
	ys := lastN(c.Years, 6)
	if n := len(ys); n >= 4 {
		first, last := ys[0], ys[n-1]
		r.HistRevenue = cagr(first.Revenue, last.Revenue, first.End, last.End)
		r.HistFCF = cagr(first.FCF, last.FCF, first.End, last.End)
	}
	return r
}
