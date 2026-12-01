package screen

import (
	"math"

	"stockscreener/internal/model"
)

// Professional metrics shown on the detail page to support the human judgement (layer 4).
// They do not affect the screen's stage or score.

type MetricPoint struct {
	End string   `json:"end"`
	TTM bool     `json:"ttm,omitempty"`
	V   *float64 `json:"v"`
}

type Metric struct {
	Name   string        `json:"name"`
	Value  *float64      `json:"value"`  // latest period that has the item
	AsOf   string        `json:"asOf"`   // that period's end (prefixed "TTM " for TTM)
	Format string        `json:"format"` // pct | x | days | num
	Tone   string        `json:"tone"`   // good | warn | bad | ""
	Note   string        `json:"note"`   // how to read it
	Series []MetricPoint `json:"series"` // fiscal years (last 6) + latest TTM
}

type MetricGroup struct {
	Title   string   `json:"title"`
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
	ImpliedGrowth float64  `json:"impliedGrowth"`
	Discount      float64  `json:"discount"`
	Terminal      float64  `json:"terminal"`
	Years         int      `json:"years"`
	HistRevenue   *float64 `json:"histRevenue"` // 5-year revenue CAGR, for comparison
	HistFCF       *float64 `json:"histFcf"`     // 5-year FCF CAGR (both ends positive)
	// The solve above prices the operating business (EV = market cap + debt − cash); these
	// show the inputs and the same solve against the market cap, for comparison.
	EVUSD       float64  `json:"evUsd"`
	ByMarketCap *float64 `json:"byMarketCap,omitempty"`
}

type Analysis struct {
	Groups     []MetricGroup `json:"groups"`
	FScore     *FScore       `json:"fscore"`
	ZScore     *ZScore       `json:"zscore"`
	ReverseDCF *ReverseDCF   `json:"reverseDcf"`
	Value      *ValueInputs  `json:"value,omitempty"`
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

	// series evaluates f on every period; f may use the previous period (nil for the first).
	series := func(f func(y, prev *model.Year) *float64) []MetricPoint {
		out := make([]MetricPoint, len(periods))
		for i := range periods {
			var prev *model.Year
			if i > 0 {
				prev = &periods[i-1]
				if periods[i].TTM { // compare TTM with the TTM a year earlier, not the overlapping fiscal year
					prev = nil
					if n := len(c.TTM); n >= 2 {
						prev = &c.TTM[n-2]
					}
				}
			}
			out[i] = MetricPoint{End: periods[i].End, TTM: periods[i].TTM, V: f(&periods[i], prev)}
		}
		return out
	}
	metric := func(name, format, note string, f func(y, prev *model.Year) *float64, grade func(*float64) string) Metric {
		s := series(f)
		m := Metric{Name: name, Format: format, Note: note, Series: s}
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
	a.Groups = append(a.Groups, MetricGroup{Title: "盈利质量", Metrics: []Metric{
		metric("FCF / 净利润", "pct", "净利润转化为自由现金流的比例；长期低于 70% 说明利润现金含金量偏弱或资本开支较重",
			func(y, _ *model.Year) *float64 { return div(y.FCF, positive(y.NetIncome)) },
			func(v *float64) string { return tone(v, 0.9, 0.7, false) }),
		metric("应计比率", "pct", "(净利润 − 经营现金流) ÷ 平均总资产；高于 10% 说明账面利润中应收与应计项目偏多，现金支撑偏弱",
			func(y, p *model.Year) *float64 {
				var pa *float64
				if p != nil {
					pa = p.Assets
				}
				return div(sub(y.NetIncome, y.OCF), avg(y.Assets, pa))
			},
			func(v *float64) string { return tone(v, 0.0, 0.1, true) }),
		metric("股权激励 / 收入", "pct", "当期确认的股权激励费用占收入的比例，用于比较薪酬负担。",
			func(y, _ *model.Year) *float64 { return div(y.SBC, y.Revenue) },
			func(v *float64) string { return tone(v, 0.03, 0.10, true) }),
		metric("扣除 SBC 后 FCF 利润率", "pct", "从自由现金流中扣除当期股权激励费用后占收入的比例。实际交付股份的价值另查权益变动表。",
			func(y, _ *model.Year) *float64 {
				if y.SBC == nil {
					return nil
				}
				return div(sub(y.FCF, y.SBC), y.Revenue)
			},
			func(v *float64) string { return tone(v, 0.10, 0.03, false) }),
		metric("资本开支 / 折旧", "x", "< 1x 代表新增投入低于存量折旧（收缩或轻资产维护）；> 2x 代表正处产能扩张期",
			func(y, _ *model.Year) *float64 { return div(y.Capex, y.DA) }, nil),
	}})
	a.Groups = append(a.Groups, MetricGroup{Title: "资本回报", Metrics: []Metric{
		metric("ROIC", "pct", "税后经营利润 ÷ 投入资本；衡量主业运用资本创造回报的效率，长期高于 15% 通常对应较强竞争壁垒",
			func(y, _ *model.Year) *float64 {
				ic := sub(add(y.Debt, y.Equity), y.Cash)
				if ic != nil && *ic <= 0 {
					ic = add(y.Debt, y.Equity)
				}
				return div(nopat(y), positive(ic))
			},
			func(v *float64) string { return tone(v, 0.15, 0.08, false) }),
		metric("ROE", "pct", "净利润 ÷ 股东权益；需结合负债率看待，高财务杠杆或大额回购缩减净资产均会推高 ROE",
			func(y, _ *model.Year) *float64 { return div(y.NetIncome, positive(y.Equity)) },
			func(v *float64) string { return tone(v, 0.15, 0.08, false) }),
		metric("毛利率", "pct", "反映产品定价权与直接成本控制能力；连续下行时需排查价格战或成本转嫁受阻",
			func(y, _ *model.Year) *float64 { return div(y.GrossProfit, y.Revenue) }, nil),
		metric("营业利润率", "pct", "主营业务核心盈利水平；走弱时需区分阶段性战略投入与费用率失控",
			func(y, _ *model.Year) *float64 { return div(y.OpIncome, y.Revenue) }, nil),
		metric("收入同比", "pct", "与上年同期同口径相比的营业收入增速",
			func(y, p *model.Year) *float64 {
				if p == nil {
					return nil
				}
				return sub(div(y.Revenue, positive(p.Revenue)), model.F(1))
			},
			func(v *float64) string { return tone(v, 0.05, -0.03, false) }),
	}})
	a.Groups = append(a.Groups, MetricGroup{Title: "偿债能力", Metrics: []Metric{
		metric("净债务 / EBITDA", "x", "按当前经营现金盈利偿还净有息负债所需年数；< 1x 稳健，> 3x 偿债压力偏高，负值代表持有净现金",
			func(y, _ *model.Year) *float64 { return div(sub(y.Debt, y.Cash), positive(ebitda(y))) },
			func(v *float64) string { return tone(v, 1, 3, true) }),
		metric("利息保障倍数", "x", "营业利润对利息支出的覆盖倍数；低于 3x 说明盈利缓冲较薄，抗周期波动能力偏弱",
			func(y, _ *model.Year) *float64 { return div(y.OpIncome, positive(y.Interest)) },
			func(v *float64) string { return tone(v, 8, 3, false) }),
		metric("流动比率", "x", "流动资产 ÷ 流动负债；衡量一年内短期债务的变现覆盖能力，< 1x 需关注短期流动性",
			func(y, _ *model.Year) *float64 { return div(y.CurAssets, positive(y.CurLiab)) },
			func(v *float64) string { return tone(v, 1.5, 1, false) }),
		metric("商誉与无形资产 / 总资产", "pct", "历史外延并购积累的溢价资产占比；高于 40% 时需留意业绩不及预期引发的商誉减值风险",
			func(y, _ *model.Year) *float64 { return div(add(y.Goodwill, y.Intangibles), positive(y.Assets)) },
			func(v *float64) string { return tone(v, 0.2, 0.4, true) }),
	}})
	shareholder := MetricGroup{Title: "股东回报与稀释"}
	// Show the current period even when it is unknown. Prior observations remain in the chart.
	addHistory := func(name, format, note string, value func(*model.Year) *float64) {
		m := metric(name, format, note, func(y, _ *model.Year) *float64 { return value(y) }, nil)
		m.Value, m.AsOf = value(&latest), latestLabel(c)
		shareholder.Metrics = append(shareholder.Metrics, m)
	}
	shareNote := "负值表示期末在外股数同比净减少。员工授股、换股并购等都会改变股数，来源需查股东权益变动表。"
	if p := latest.ShareComparison; p != nil && p.Basis == "outstanding" && p.Current >= p.Prior && positive(latest.Buyback) != nil {
		shareNote = "本期有现金回购，期末在外股数仍未减少。" + shareNote
	}
	addHistory("期末在外股数同比", "pct", shareNote,
		func(y *model.Year) *float64 { return shareChange(y, false) })
	addHistory("加权平均股数同比（近似）", "pct", "缺少可比期末股数时，比较同一财报中两个财年或两个单季的加权平均股数。优先用基本股数，其次用稀释股数。",
		func(y *model.Year) *float64 { return shareChange(y, true) })
	addHistory("现金回购 / 股权激励费用", "x", "比较回购支出与当期确认的薪酬费用。判断稀释程度需要实际交付的股份数量。",
		func(y *model.Year) *float64 { return div(cashAmount(y.Buyback), positive(y.SBC)) })
	addHistory("回购 + 分红 / FCF", "pct", "同期现金回购与分红支出合计占自由现金流的比例。",
		func(y *model.Year) *float64 { return div(grossDistribution(y), positive(y.FCF)) })

	var capLocal *float64
	if v != nil && !v.MarketCapEstimated && v.MarketCapUSD > 0 && fxLatest > 0 {
		capLocal = model.F(v.MarketCapUSD * fxLatest)
	}
	addYield := func(name, note string, cash *float64) {
		if capLocal == nil {
			note += "当前缺少可核对的公司市值或汇率。"
		}
		shareholder.Metrics = append(shareholder.Metrics, Metric{Name: name, Format: "pct",
			Note: note, AsOf: latestLabel(c), Value: div(cash, capLocal)})
	}
	buyback, dividends, issued := cashAmount(latest.Buyback), cashAmount(latest.Dividends), cashAmount(latest.ShareIssuance)
	gross := grossDistribution(&latest)
	addYield("分红收益率", "同期现金分红 ÷ 当前公司市值。", dividends)
	addYield("毛回购收益率", "同期现金回购支出 ÷ 当前公司市值。持股比例的变化见期末股数同比。", buyback)
	addYield("毛现金分配收益率", "同期现金回购与分红合计 ÷ 当前公司市值。回购现金付给卖出股份的股东。", gross)
	scope := ""
	if common := latest.CommonStockCash; issued == nil && common != nil {
		buyback, issued = cashAmount(&common.Repurchases), cashAmount(&common.Proceeds)
		gross = cashTotal(buyback, cashAmount(common.Dividends))
		scope = "本期按普通股专项披露计算。"
	} else if issued == nil {
		scope = "本期缺少可核对的发行收现金额。"
	}
	addYield("净回购收益率（现金口径）", "（回购支出 − 发行股票收现）÷ 当前公司市值。负值表示发行收现超过回购支出。"+scope, sub(buyback, issued))
	addYield("净股东收益率（现金口径）", "（回购支出 + 分红 − 发行股票收现）÷ 当前公司市值。非现金授股与换股并购的影响体现在股数中。"+scope, sub(gross, issued))
	a.Groups = append(a.Groups, shareholder)
	a.Groups = append(a.Groups, MetricGroup{Title: "营运效率", Metrics: []Metric{
		metric("应收账款周转天数", "days", "下游客户平均回款天数；周转显著放慢时，需留意是否通过放宽信用账期维持收入增长",
			func(y, _ *model.Year) *float64 {
				d := div(y.Receivables, positive(y.Revenue))
				if d == nil {
					return nil
				}
				return model.F(*d * 365)
			}, nil),
		metric("存货周转天数", "days", "存货平均消化周期；天数持续拉长通常反映终端销售放缓或库存积压",
			func(y, _ *model.Year) *float64 {
				d := div(y.Inventory, positive(cogs(y)))
				if d == nil {
					return nil
				}
				return model.F(*d * 365)
			}, nil),
		metric("研发 / 收入", "pct", "研发投入占营业收入比重，反映产品迭代与技术壁垒投入强度",
			func(y, _ *model.Year) *float64 { return div(y.RD, y.Revenue) }, nil),
		metric("销售及管理费用 / 收入", "pct", "期间费用占收入比重；费用率上升而收入停滞，通常表明获客成本上升或规模效应减弱",
			func(y, _ *model.Year) *float64 { return div(y.SGA, y.Revenue) }, nil),
	}})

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
	var cur, prev model.Year
	period := ""
	switch {
	case len(c.TTM) >= 2:
		cur, prev = c.TTM[len(c.TTM)-1], c.TTM[len(c.TTM)-2]
		period = "TTM " + cur.End + " 对比一年前"
	case len(c.Years) >= 2:
		cur, prev = c.Years[len(c.Years)-1], c.Years[len(c.Years)-2]
		period = "财年 " + cur.End + " 对比上一财年"
	default:
		return nil
	}
	if cur.Assets == nil || prev.Assets == nil || cur.NetIncome == nil || prev.NetIncome == nil {
		return nil
	}
	roa := func(y model.Year) float64 { return *y.NetIncome / *y.Assets }
	lev := func(y model.Year) float64 { return orZero(y.Debt) / *y.Assets }
	cr := func(y model.Year) *float64 { return div(y.CurAssets, positive(y.CurLiab)) }
	gm := func(y model.Year) *float64 { return div(y.GrossProfit, positive(y.Revenue)) }
	turn := func(y model.Year) *float64 { return div(y.Revenue, y.Assets) }
	gt := func(a, b *float64) bool { return a != nil && b != nil && *a > *b }
	items := []ScoreItem{
		{"净利润为正", *cur.NetIncome > 0},
		{"经营现金流为正", *cur.OCF > 0},
		{"ROA 提高", roa(cur) > roa(prev)},
		{"经营现金流 > 净利润", *cur.OCF > *cur.NetIncome},
		{"杠杆下降", lev(cur) <= lev(prev)},
		{"流动比率提高", gt(cr(cur), cr(prev))},
		{"加权平均股数增幅 ≤ 0.5%", cur.Shares != nil && prev.Shares != nil && *cur.Shares <= *prev.Shares*1.005},
		{"毛利率提高", gt(gm(cur), gm(prev))},
		{"资产周转率提高", gt(turn(cur), turn(prev))},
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
		y.OpIncome == nil || y.Revenue == nil {
		return nil
	}
	ta := *y.Assets
	z := 1.2*(*y.CurAssets-*y.CurLiab)/ta + 1.4*orZero(y.Retained)/ta + 3.3**y.OpIncome/ta +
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
	latest := c.Latest()
	ev := v.MarketCapUSD + (orZero(latest.Debt)-orZero(latest.Cash))/fx
	if ev <= 0 {
		return nil
	}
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
	if g == nil {
		return nil
	}
	r := &ReverseDCF{ImpliedGrowth: *g, Discount: dcfDiscount, Terminal: dcfTerminal, Years: dcfYears, EVUSD: ev}
	if math.Abs(ev-v.MarketCapUSD) > 0.02*v.MarketCapUSD {
		r.ByMarketCap = solve(v.MarketCapUSD)
	}
	ys := lastN(c.Years, 6)
	if n := len(ys); n >= 4 {
		first, last := ys[0], ys[n-1]
		years := float64(n - 1)
		if first.Revenue != nil && last.Revenue != nil && *first.Revenue > 0 && *last.Revenue > 0 {
			r.HistRevenue = model.F(math.Pow(*last.Revenue / *first.Revenue, 1/years) - 1)
		}
		if *first.FCF > 0 && *last.FCF > 0 {
			r.HistFCF = model.F(math.Pow(*last.FCF / *first.FCF, 1/years) - 1)
		}
	}
	return r
}
