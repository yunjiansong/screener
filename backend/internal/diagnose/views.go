package diagnose

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"stockscreener/internal/store"
	"strings"
	"time"

	"stockscreener/internal/model"
	"stockscreener/internal/profile"
	"stockscreener/internal/screen"
	"stockscreener/internal/yahoo"
)

var (
	adverseHeadline = regexp.MustCompile("(?i)收购|并购|亏损|诉讼|调查|处罚|下调|下滑|loss|acqui|suit|probe|decline")
	marketHeadline  = regexp.MustCompile("(?i)股价|股票价格|目标价|市值|每股|估值|涨跌|上涨|下跌|暴涨|暴跌|price|shares?|market.?cap|p.?fcf|dcf|drawdown|trading|stock|valuation|multiple|\\$[0-9]")
	acqHeadline     = regexp.MustCompile("(?i)收购|并购|acqui|merger")
)

// BusinessPeriodRow is one fiscal year or TTM period with full fundamental ratios.
type BusinessPeriodRow struct {
	Period           string                 `json:"期间"`
	Revenue          *float64               `json:"收入,omitempty"`
	GrossProfit      *float64               `json:"毛利,omitempty"`
	GrossMargin      *float64               `json:"毛利率,omitempty"`
	OpIncome         *float64               `json:"营业利润,omitempty"`
	OpMargin         *float64               `json:"营业利润率,omitempty"`
	RevGrowth        *float64               `json:"营收增速,omitempty"`
	NetIncome        *float64               `json:"净利润,omitempty"`
	OCF              *float64               `json:"经营现金流,omitempty"`
	Capex            *float64               `json:"资本开支,omitempty"`
	FCF              *float64               `json:"FCF,omitempty"`
	OwnerFCF         *float64               `json:"股东FCF,omitempty"`
	SBC              *float64               `json:"股权激励SBC,omitempty"`
	SBCToFCF         *float64               `json:"SBC占FCF,omitempty"`
	OwnerFCFCover    *float64               `json:"股东FCF对股东回报覆盖倍数,omitempty"`
	Cash             *float64               `json:"现金及短投,omitempty"`
	Debt             *float64               `json:"有息负债,omitempty"`
	NetCash          *float64               `json:"净现金,omitempty"`
	Equity           *float64               `json:"股东权益,omitempty"`
	InterestCover    *float64               `json:"利息保障倍数,omitempty"`
	PayablesDays     *float64               `json:"期末应付账款天数,omitempty"`
	RestrictedCash   *float64               `json:"受限资金,omitempty"`
	ShortInvestments *float64               `json:"短期投资,omitempty"`
	Minority         *float64               `json:"少数股东权益,omitempty"`
	PayablesChange   *float64               `json:"应付款变动_源表口径,omitempty"`
	InventoryChange  *float64               `json:"存货变动_源表口径,omitempty"`
	Source           string                 `json:"来源,omitempty"`
	QuarterSBC       *float64               `json:"SBC_最近单季,omitempty"`
	NetCashQoQ       *float64               `json:"净现金环比,omitempty"`
	Buyback          *float64               `json:"回购支出,omitempty"`
	Dividends        *float64               `json:"分红,omitempty"`
	ShareIssuance    *float64               `json:"发行股票收现,omitempty"`
	CommonStockCash  *model.CommonStockCash `json:"普通股现金变动,omitempty"`
	Shares           *float64               `json:"加权平均股数（优先稀释口径）,omitempty"`
	ShareComparison  *model.ShareComparison `json:"股数同口径比较,omitempty"`
	NetBuybackRatio  *float64               `json:"同口径净缩股比例,omitempty"`
	DataIssue        string                 `json:"资本开支校验,omitempty"`
	Note             string                 `json:"注,omitempty"`
}

// CompactPeriodRow carries the condensed financial columns used by triage & expectations.
type CompactPeriodRow struct {
	Period      string   `json:"期间"`
	Revenue     *float64 `json:"收入,omitempty"`
	GrossMargin *float64 `json:"毛利率,omitempty"`
	OpMargin    *float64 `json:"营业利润率,omitempty"`
	OCF         *float64 `json:"经营现金流,omitempty"`
	Capex       *float64 `json:"资本开支,omitempty"`
	FCF         *float64 `json:"FCF,omitempty"`
	SBC         *float64 `json:"股权激励SBC,omitempty"`
	NetCash     *float64 `json:"净现金,omitempty"`
	Debt        *float64 `json:"有息负债,omitempty"`
}

type EventItem struct {
	Date  string   `json:"日期"`
	Title string   `json:"标题"`
	Move  *float64 `json:"当日变动,omitempty"`
}

type CashDiscountCase struct {
	CashFactor   float64  `json:"现金折算"`
	CoreEVUSD    float64  `json:"主业EV_USD"`
	EVToOwnerFCF *float64 `json:"EV/股东FCF,omitempty"`
}

type HoldingsChangeView struct {
	AsOf      string               `json:"持仓截至"`
	Increased profile.PositionMove `json:"增持"`
	Decreased profile.PositionMove `json:"减持"`
	New       profile.PositionMove `json:"新进"`
	SoldOut   profile.PositionMove `json:"清仓"`
}

// BlindBusinessView physically excludes all price, market cap, FX, valuation, and DCF
// fields at the Go type level so blind-price analyses (business_quality, moat) cannot leak market prices.
type BlindBusinessView struct {
	Company    string                          `json:"公司"`
	Currency   string                          `json:"报告币种"`
	Taxonomy   string                          `json:"准则"`
	DataIssue  string                          `json:"完整度"`
	Financials []BusinessPeriodRow             `json:"财务"`
	Segments   []profile.Segment               `json:"分部,omitempty"`
	Efficiency map[string][]screen.MetricPoint `json:"财务效率"`
	Events     []EventItem                     `json:"近期事件,omitempty"`
}

// TriageContextView supplies compact fundamentals, valuation multiples, reverse DCF, and earnings headlines.
type TriageContextView struct {
	Company         string              `json:"公司"`
	Currency        string              `json:"报告币种"`
	Industry        string              `json:"行业"`
	DataIssue       string              `json:"完整度"`
	Financials      []CompactPeriodRow  `json:"财务"`
	Segments        []profile.Segment   `json:"分部,omitempty"`
	Price           float64             `json:"price,omitempty"`
	Quote           *screen.MarketQuote `json:"行情,omitempty"`
	FX              float64             `json:"汇率,omitempty"`
	Multiple        *float64            `json:"估值倍数,omitempty"`
	Percentile      *float64            `json:"历史分位,omitempty"`
	DownsidePrice   *float64            `json:"低谷下行价格,omitempty"`
	ReverseDCF      *screen.ReverseDCF  `json:"双口径反向估值,omitempty"`
	NetCashToMktCap *float64            `json:"净现金占市值,omitempty"`
	Events          []EventItem         `json:"近期事件,omitempty"`
}

// ExpectationsOddsView supplies reverse DCF expectations, cash discount scenarios, and trough owner FCF.
type ExpectationsOddsView struct {
	Company         string              `json:"公司"`
	Currency        string              `json:"报告币种"`
	DataIssue       string              `json:"完整度"`
	Financials      []CompactPeriodRow  `json:"财务"`
	MinVerifiedOFCF *float64            `json:"近五财年最低已核验股东FCF,omitempty"`
	Price           float64             `json:"price,omitempty"`
	Quote           *screen.MarketQuote `json:"行情,omitempty"`
	FX              float64             `json:"汇率,omitempty"`
	Multiple        *float64            `json:"估值倍数,omitempty"`
	Percentile      *float64            `json:"历史分位,omitempty"`
	DownsidePrice   *float64            `json:"低谷下行价格,omitempty"`
	ReverseDCF      *screen.ReverseDCF  `json:"双口径反向估值,omitempty"`
	NetCashToMktCap *float64            `json:"净现金占市值,omitempty"`
	CashCases       []CashDiscountCase  `json:"现金折算情景,omitempty"`
	QuickTriage     string              `json:"速诊,omitempty"`
}

// PreMortemView supplies full fundamentals, efficiency trends, market context, and adverse news.
type PreMortemView struct {
	Company         string                          `json:"公司"`
	Currency        string                          `json:"报告币种"`
	Taxonomy        string                          `json:"准则"`
	DataIssue       string                          `json:"完整度"`
	Financials      []BusinessPeriodRow             `json:"财务"`
	Segments        []profile.Segment               `json:"分部,omitempty"`
	Efficiency      map[string][]screen.MetricPoint `json:"财务效率"`
	Price           float64                         `json:"price,omitempty"`
	Quote           *screen.MarketQuote             `json:"行情,omitempty"`
	FX              float64                         `json:"汇率,omitempty"`
	Multiple        *float64                        `json:"估值倍数,omitempty"`
	Percentile      *float64                        `json:"历史分位,omitempty"`
	DownsidePrice   *float64                        `json:"低谷下行价格,omitempty"`
	NetCashToMktCap *float64                        `json:"净现金占市值,omitempty"`
	QuickTriage     string                          `json:"速诊,omitempty"`
	Events          []EventItem                     `json:"近期事件,omitempty"`
}

// PriceAnomalyView supplies recent 60 trading sessions, peer returns, volume change, SMAs, and 13F shifts.
type PriceAnomalyView struct {
	Company      string              `json:"公司"`
	Currency     string              `json:"报告币种"`
	DailyBars    []yahoo.Bar         `json:"交易日,omitempty"`
	PeerReturns  map[string]float64  `json:"同窗口同行涨跌幅,omitempty"`
	VolumeChange *float64            `json:"最近30日均量变化,omitempty"`
	PeriodReturn *float64            `json:"区间涨跌幅,omitempty"`
	SMADev       map[int]float64     `json:"均线偏离,omitempty"`
	Holdings     *HoldingsChangeView `json:"机构筹码,omitempty"`
	Events       []EventItem         `json:"近期事件,omitempty"`
}

type SavedL4Summary struct {
	Date         string               `json:"日期"`
	Verdict      string               `json:"判断"`
	Worry        string               `json:"担忧"`
	Why          string               `json:"依据"`
	Note         string               `json:"笔记"`
	Falsify      string               `json:"证伪"`
	FalsifyRules []screen.FalsifyRule `json:"阈值"`
}

type DriftMetricDiff struct {
	Metric  string   `json:"metric"`
	PrevVal any      `json:"prev_val"`
	CurrVal any      `json:"curr_val"`
	Delta   *float64 `json:"delta"`
	Status  string   `json:"status"`
	Display string   `json:"display,omitempty"`
}

type DriftRuleEval struct {
	Rule    screen.FalsifyRule `json:"rule"`
	Status  string             `json:"status"`
	PrevVal *float64           `json:"prev_val,omitempty"`
	CurrVal *float64           `json:"curr_val,omitempty"`
}

// ThesisDriftView compares the saved L4 thesis & frozen metrics against current reality.
type ThesisDriftView struct {
	SavedL4      SavedL4Summary    `json:"saved_l4"`
	SnapshotDiff []DriftMetricDiff `json:"snapshot_diff"`
	RuleEval     []DriftRuleEval   `json:"rule_eval"`
	NewEvents    []string          `json:"新增事件,omitempty"`
}

func resolveAsof(in *inputs) string {
	if in.asof != "" {
		return in.asof
	}
	if in.e.Quote != nil && in.e.Quote.Date != "" {
		return in.e.Quote.Date
	}
	return time.Now().Format(time.DateOnly)
}

func buildBusinessRows(e *screen.Evaluation, maxYears int) []BusinessPeriodRow {
	years := e.Years
	if maxYears > 0 && len(years) > maxYears {
		years = years[len(years)-maxYears:]
	}
	periods := slices.Clone(years)
	if len(e.TTM) > 0 {
		periods = append(periods, e.TTM[len(e.TTM)-1])
	}
	rows := make([]BusinessPeriodRow, 0, len(periods))
	var prevRev *float64
	for _, y := range periods {
		label := "财年 " + y.End
		if y.TTM {
			label = "TTM 截至 " + y.End
		}
		src := y.Source
		if src == "" {
			src = "SEC XBRL"
		}
		row := BusinessPeriodRow{
			Period:           label,
			Revenue:          y.Revenue,
			GrossProfit:      y.GrossProfit,
			OpIncome:         y.OpIncome,
			NetIncome:        y.NetIncome,
			OCF:              y.OCF,
			Cash:             y.Cash,
			Debt:             y.Debt,
			Equity:           y.Equity,
			RestrictedCash:   y.RestrictedCash,
			ShortInvestments: y.ShortInvestments,
			Minority:         y.Minority,
			PayablesChange:   y.PayablesChange,
			InventoryChange:  y.InventoryChange,
			Source:           src,
			QuarterSBC:       y.QuarterSBC,
			NetCashQoQ:       y.NetCashQoQ,
			Buyback:          y.Buyback,
			Dividends:        y.Dividends,
			ShareIssuance:    y.ShareIssuance,
			CommonStockCash:  y.CommonStockCash,
			ShareComparison:  y.ShareComparison,
			DataIssue:        y.DataIssue,
			SBC:              y.SBC,
		}
		if y.Source != "yahoo" || y.ShareComparison != nil {
			row.Shares = y.Shares
		}
		if y.DataIssue == "" {
			row.Capex = y.Capex
			row.FCF = y.FCF
			if y.SBC != nil && y.FCF != nil {
				row.OwnerFCF = model.F(*y.FCF - *y.SBC)
			}
		}
		if y.ShareComparison != nil && y.ShareComparison.Prior > 0 {
			row.NetBuybackRatio = model.F(1 - y.ShareComparison.Current/y.ShareComparison.Prior)
		}
		if y.CapexImputed {
			row.Note = "资本开支未披露，按历史比例估算"
		}
		if y.Interest != nil && *y.Interest > 0 && y.OpIncome != nil {
			row.InterestCover = model.F(*y.OpIncome / *y.Interest)
		}
		if y.Revenue != nil && y.GrossProfit != nil && *y.Revenue > *y.GrossProfit && y.Payables != nil {
			row.PayablesDays = model.F(365 * *y.Payables / (*y.Revenue - *y.GrossProfit))
		}
		if y.FCF != nil && *y.FCF > 0 && y.DataIssue == "" && y.SBC != nil {
			row.SBCToFCF = model.F(*y.SBC / *y.FCF)
			if y.Dividends != nil && y.Buyback != nil && *y.Dividends+*y.Buyback > 0 {
				row.OwnerFCFCover = model.F((*y.FCF - *y.SBC) / (*y.Dividends + *y.Buyback))
			}
		}
		if y.Revenue != nil && *y.Revenue > 0 {
			if y.OpIncome != nil {
				row.OpMargin = model.F(*y.OpIncome / *y.Revenue)
			}
			if y.GrossProfit != nil {
				row.GrossMargin = model.F(*y.GrossProfit / *y.Revenue)
			}
			if !y.TTM && prevRev != nil && *prevRev > 0 {
				row.RevGrowth = model.F(*y.Revenue / *prevRev - 1)
			}
		}
		prevRev = y.Revenue
		if y.Cash != nil && y.Debt != nil {
			row.NetCash = model.F(*y.Cash - *y.Debt)
		}
		rows = append(rows, row)
	}
	return rows
}

func toCompactRows(rows []BusinessPeriodRow) []CompactPeriodRow {
	out := make([]CompactPeriodRow, len(rows))
	for i, r := range rows {
		out[i] = CompactPeriodRow{
			Period:      r.Period,
			Revenue:     r.Revenue,
			GrossMargin: r.GrossMargin,
			OpMargin:    r.OpMargin,
			OCF:         r.OCF,
			Capex:       r.Capex,
			FCF:         r.FCF,
			SBC:         r.SBC,
			NetCash:     r.NetCash,
			Debt:        r.Debt,
		}
	}
	return out
}

func extractSegments(p *profile.Profile) []profile.Segment {
	if p == nil || p.Revenue == nil {
		return nil
	}
	for _, b := range p.Revenue.Breakdowns {
		if b.Kind == "segment" {
			return b.Items
		}
	}
	return nil
}

func extractEfficiency(e *screen.Evaluation) map[string][]screen.MetricPoint {
	metrics := map[string][]screen.MetricPoint{}
	if e.Analysis == nil {
		return metrics
	}
	for _, g := range e.Analysis.Groups {
		for _, m := range g.Metrics {
			matched := m.Key == screen.MetricDSO || m.Key == screen.MetricDIO ||
				m.Key == screen.MetricInterestCoverage || m.Key == screen.MetricROIC ||
				(m.Key == "" && (strings.Contains(m.Name, "周转天数") || strings.Contains(m.Name, "保障倍数") || strings.Contains(m.Name, "ROIC")))
			if matched {
				metrics[m.Name] = m.Series
			}
		}
	}
	return metrics
}

func filterEvents(in *inputs, asof, kind string) []EventItem {
	if in.p == nil {
		return nil
	}
	day, _ := time.Parse(time.DateOnly, asof)
	since := day.AddDate(0, 0, -60).Format(time.DateOnly)
	var out []EventItem
	for _, n := range in.p.News {
		if len(n.Time) < 10 || n.Time[:10] > asof || n.Time[:10] < since {
			continue
		}
		row := EventItem{Date: n.Time[:10], Title: n.Title}
		switch kind {
		case "price_anomaly":
			if n.Move == nil {
				continue
			}
			row.Move = n.Move
		case "business_quality":
			if !acqHeadline.MatchString(n.Title) || marketHeadline.MatchString(n.Title) {
				continue
			}
			if p := in.e.CurrentPrice(); p > 0 && strings.Contains(n.Title, fmt.Sprintf("%.2f", p)) {
				continue
			}
		case "pre_mortem":
			if n.Type == "评级" || !adverseHeadline.MatchString(n.Title+" "+n.TitleEn) {
				continue
			}
		case "ai_triage":
			if n.Type != "财报" {
				continue
			}
		}
		out = append(out, row)
		if len(out) == 8 {
			break
		}
	}
	return out
}

func resolveFXAndNetCash(e *screen.Evaluation) (fx float64, netCashRatio *float64) {
	fx = e.FX
	if e.Currency == "USD" {
		fx = 1
	}
	latest := e.Latest()
	if latest.Cash != nil && latest.Debt != nil && fx > 0 && e.Quote != nil && e.Quote.Cap > 0 {
		net := (*latest.Cash - *latest.Debt) / fx
		netCashRatio = model.F(net / e.Quote.Cap)
	}
	return fx, netCashRatio
}

func quickTriageSummary(in *inputs) string {
	if in.last != nil && store.MatchesFiling(in.last.FilingHash, in.last.SnapshotID, in.e.FilingHash, in.e.SnapshotID) {
		var last Result
		if json.Unmarshal(in.last.Result, &last) == nil && last.Summary != "" {
			rs := []rune(last.Summary)
			return string(rs[:min(35, len(rs))])
		}
	}
	return ""
}

func buildBlindBusinessView(in *inputs) (any, error) {
	e := in.e
	asof := resolveAsof(in)
	return BlindBusinessView{
		Company:    e.Name,
		Currency:   e.Currency,
		Taxonomy:   e.Taxonomy,
		DataIssue:  e.Latest().DataIssue,
		Financials: buildBusinessRows(e, 0),
		Segments:   extractSegments(in.p),
		Efficiency: extractEfficiency(e),
		Events:     filterEvents(in, asof, "business_quality"),
	}, nil
}

func buildTriageContextView(in *inputs) (any, error) {
	e := in.e
	asof := resolveAsof(in)
	fx, netCashRatio := resolveFXAndNetCash(e)
	v := TriageContextView{
		Company:         e.Name,
		Currency:        e.Currency,
		Industry:        strings.Trim(e.Sector+" / "+e.Industry, " / "),
		DataIssue:       e.Latest().DataIssue,
		Financials:      toCompactRows(buildBusinessRows(e, 6)),
		Segments:        extractSegments(in.p),
		Price:           e.CurrentPrice(),
		Quote:           e.Quote,
		FX:              fx,
		NetCashToMktCap: netCashRatio,
		Events:          filterEvents(in, asof, "ai_triage"),
	}
	if val := e.Valuation; val != nil {
		v.Multiple, v.Percentile, v.DownsidePrice = val.Multiple, val.Percentile, val.DownsidePrice
	}
	if e.Analysis != nil {
		v.ReverseDCF = e.Analysis.ReverseDCF
	}
	return v, nil
}

func buildExpectationsOddsView(in *inputs) (any, error) {
	e := in.e
	latest := e.Latest()
	fx, netCashRatio := resolveFXAndNetCash(e)
	years := e.Years[max(0, len(e.Years)-5):]
	var low *float64
	for _, y := range years {
		if y.FCF != nil && y.SBC != nil && !y.CapexImputed {
			val := *y.FCF - *y.SBC
			if low == nil || val < *low {
				low = &val
			}
		}
	}
	var cases []CashDiscountCase
	if latest.Cash != nil && latest.Debt != nil && fx > 0 && e.Quote != nil && e.Quote.Cap > 0 {
		net := (*latest.Cash - *latest.Debt) / fx
		for _, f := range []float64{1, .5, 0} {
			ev := e.Quote.Cap - math.Min(0, net) - math.Max(0, net)*f
			c := CashDiscountCase{CashFactor: f, CoreEVUSD: ev}
			if latest.DataIssue == "" && latest.FCF != nil && latest.SBC != nil && *latest.FCF > *latest.SBC {
				c.EVToOwnerFCF = model.F(ev * fx / (*latest.FCF - *latest.SBC))
			}
			cases = append(cases, c)
		}
	}
	v := ExpectationsOddsView{
		Company:         e.Name,
		Currency:        e.Currency,
		DataIssue:       latest.DataIssue,
		Financials:      toCompactRows(buildBusinessRows(e, 5)),
		MinVerifiedOFCF: low,
		Price:           e.CurrentPrice(),
		Quote:           e.Quote,
		FX:              fx,
		NetCashToMktCap: netCashRatio,
		CashCases:       cases,
		QuickTriage:     quickTriageSummary(in),
	}
	if val := e.Valuation; val != nil {
		v.Multiple, v.Percentile, v.DownsidePrice = val.Multiple, val.Percentile, val.DownsidePrice
	}
	if e.Analysis != nil {
		v.ReverseDCF = e.Analysis.ReverseDCF
	}
	return v, nil
}

func buildPreMortemView(in *inputs) (any, error) {
	e := in.e
	asof := resolveAsof(in)
	fx, netCashRatio := resolveFXAndNetCash(e)
	v := PreMortemView{
		Company:         e.Name,
		Currency:        e.Currency,
		Taxonomy:        e.Taxonomy,
		DataIssue:       e.Latest().DataIssue,
		Financials:      buildBusinessRows(e, 5),
		Segments:        extractSegments(in.p),
		Efficiency:      extractEfficiency(e),
		Price:           e.CurrentPrice(),
		Quote:           e.Quote,
		FX:              fx,
		NetCashToMktCap: netCashRatio,
		QuickTriage:     quickTriageSummary(in),
		Events:          filterEvents(in, asof, "pre_mortem"),
	}
	if val := e.Valuation; val != nil {
		v.Multiple, v.Percentile, v.DownsidePrice = val.Multiple, val.Percentile, val.DownsidePrice
	}
	return v, nil
}

func buildPriceAnomalyView(in *inputs) (any, error) {
	e := in.e
	asof := resolveAsof(in)
	bars := in.daily[max(0, len(in.daily)-60):]
	v := PriceAnomalyView{
		Company:   e.Name,
		Currency:  e.Currency,
		DailyBars: bars,
		Events:    filterEvents(in, asof, "price_anomaly"),
	}
	if len(bars) == 60 {
		peers := map[string]float64{}
		for ticker, series := range in.peerBars {
			var start, end float64
			for _, b := range series {
				if b.Date == bars[0].Date {
					start = b.Close
				}
				if b.Date == bars[59].Date {
					end = b.Close
				}
			}
			if start > 0 && end > 0 {
				peers[ticker] = end/start - 1
			}
		}
		if len(peers) > 0 {
			v.PeerReturns = peers
		}
		first, second := 0., 0.
		for i, b := range bars {
			if i < 30 {
				first += b.Volume
			} else {
				second += b.Volume
			}
		}
		if first > 0 {
			v.VolumeChange = model.F(second/first - 1)
		}
		if bars[0].Close > 0 {
			v.PeriodReturn = model.F(bars[59].Close/bars[0].Close - 1)
		}
	}
	if e.Quote != nil && len(e.Quote.SMA) > 0 {
		dev := map[int]float64{}
		for n, s := range e.Quote.SMA {
			if s != nil && *s > 0 {
				dev[n] = e.Quote.Price / *s - 1
			}
		}
		if len(dev) > 0 {
			v.SMADev = dev
		}
	}
	if in.p != nil && in.p.Holdings != nil {
		h := in.p.Holdings
		v.Holdings = &HoldingsChangeView{
			AsOf:      h.AsOf,
			Increased: h.Increased,
			Decreased: h.Decreased,
			New:       h.New,
			SoldOut:   h.SoldOut,
		}
	}
	return v, nil
}

func buildThesisDriftView(in *inputs) (any, error) {
	j := in.j
	if !HasL4(j) {
		return nil, fmt.Errorf("%s", L4Required)
	}
	var saved struct {
		Metrics   map[string]float64
		DataIssue *string
		At        string
	}
	_ = json.Unmarshal(j.Snapshot, &saved)
	values := screen.FalsifyMetrics(in.e, in.e.CurrentPrice())
	keys := []string{"price", "opMargin", "grossMargin", "ocf", "fcf", "netCash", "netCashQoQ", "debt"}
	for k := range saved.Metrics {
		if strings.HasPrefix(k, "segment:") {
			keys = append(keys, k)
		}
	}
	if in.p != nil && in.p.Revenue != nil {
		for k, v := range in.p.Revenue.SegmentProfit {
			key := "segment:" + k
			values[key] = v
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	pctKeys := map[string]bool{"opMargin": true, "grossMargin": true, "netCashQoQ": true}
	var diffs []DriftMetricDiff
	for _, k := range keys {
		old, ok := saved.Metrics[k]
		cur, has := values[k]
		row := DriftMetricDiff{Metric: k, Status: "DATA_MISSING"}
		if ok {
			row.PrevVal = old
		}
		if has {
			row.CurrVal = cur
		}
		if ok && has {
			diff := cur - old
			row.Delta = model.F(diff)
			row.Status = "UNCHANGED"
			if old != cur {
				row.Status = "CHANGED"
			}
			if pctKeys[k] {
				sign := ""
				if diff > 0 {
					sign = "+"
				}
				row.Display = fmt.Sprintf("%.1f%% → %.1f%%（%s%.1f 个百分点）", old*100, cur*100, sign, diff*100)
			}
		}
		diffs = append(diffs, row)
	}
	diStatus := "DATA_MISSING"
	if saved.DataIssue != nil {
		diStatus = "UNCHANGED"
		if *saved.DataIssue != in.e.Latest().DataIssue {
			diStatus = "CHANGED"
		}
	}
	diffs = append(diffs, DriftMetricDiff{
		Metric:  "dataIntegrity",
		PrevVal: saved.DataIssue,
		CurrVal: in.e.Latest().DataIssue,
		Status:  diStatus,
	})
	var rules []DriftRuleEval
	for _, r := range j.FalsifyRules {
		status := "DATA_MISSING"
		if v, ok := values[r.Metric]; ok {
			status = "SAFE"
			if len(screen.EvalFalsify([]screen.FalsifyRule{r}, values)) > 0 {
				status = "TRIGGERED"
			} else if math.Abs(v-r.Value) <= .1*math.Abs(r.Value) {
				status = "APPROACHING"
			}
		}
		row := DriftRuleEval{Rule: r, Status: status}
		if v, ok := saved.Metrics[r.Metric]; ok {
			row.PrevVal = model.F(v)
		}
		if v, ok := values[r.Metric]; ok {
			row.CurrVal = model.F(v)
		}
		rules = append(rules, row)
	}
	var events []string
	if in.p != nil {
		for _, n := range in.p.News {
			if n.Time > j.UpdatedAt && (n.Type == "财报" || adverseHeadline.MatchString(n.Title)) {
				events = append(events, n.Title)
				if len(events) == 8 {
					break
				}
			}
		}
	}
	return ThesisDriftView{
		SavedL4: SavedL4Summary{
			Date:         j.UpdatedAt,
			Verdict:      j.Verdict,
			Worry:        j.Worry,
			Why:          j.Why,
			Note:         j.Note,
			Falsify:      j.Falsify,
			FalsifyRules: j.FalsifyRules,
		},
		SnapshotDiff: diffs,
		RuleEval:     rules,
		NewEvents:    events,
	}, nil
}
