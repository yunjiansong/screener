// Package screen implements the four-layer "convex mispricing" funnel:
//
//	Layer 1 quality     – durable cash generation, margins/ROIC as moat footprints, sane balance sheet
//	Layer 2 dislocation – price far below its 5y high and cheap vs its own history, fundamentals intact
//	Layer 3 convexity   – re-rating upside to a capped median multiple vs trough owner FCF downside
//	Layer 4 judgement   – external vs internal cause; the system only offers hints, the human decides
package screen

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
	"stockscreener/internal/trend"
	"stockscreener/internal/yahoo"
)

const taxRate = 0.21

type Check struct {
	Layer int    `json:"layer"`
	Name  string `json:"name"`
	Pass  bool   `json:"pass"`
	Value string `json:"value"`
	Rule  string `json:"rule"`
	Near  bool   `json:"near,omitempty"` // passed, but close to the threshold
	Warn  bool   `json:"warn,omitempty"` // a trend warning: never fails the layer, only flags it
}

// nearMargin: a passing value counts as borderline when it sits within this fraction
// of the threshold (40% of |threshold|).
const nearMargin = 0.4

// near flags a passing value close to its threshold (min-type when atLeast).
func near(v *float64, threshold float64, atLeast bool) bool {
	return nearIn(v, threshold, math.Abs(threshold), atLeast)
}

// nearIn is near for bounded ratios, where the margin is a share of the room between the
// threshold and the natural bound (e.g. "≥ 90% of the 3y high" has only 10 points of room).
func nearIn(v *float64, threshold, room float64, minimum bool) bool {
	if v == nil {
		return false
	}
	m := room * nearMargin
	if minimum {
		return atLeast(v, threshold) && *v < threshold+m
	}
	return atMost(v, threshold) && *v > threshold-m
}

type Hint struct {
	Kind string `json:"kind"` // external | internal | positive
	Text string `json:"text"`
}

type Quality struct {
	Years          int      `json:"years"`
	FCFPositive5   int      `json:"fcfPositive5"`
	FCFMargin      *float64 `json:"fcfMargin"`
	GrossMargin    *float64 `json:"grossMargin"`
	GrossMarginStd *float64 `json:"grossMarginStd"`
	OpMargin       *float64 `json:"opMargin"`
	OpMarginStd    *float64 `json:"opMarginStd"`
	ROIC           *float64 `json:"roic"`
	RevenueCAGR    *float64 `json:"revenueCagr"`
	NetDebtToFCF   *float64 `json:"netDebtToFcf"`
	NetCash        bool     `json:"netCash"`
	NetCashFloor   *float64 `json:"netCashFloor,omitempty"` // cash less all liabilities, when interest-bearing debt is not separately tagged
	ShareChange    *float64 `json:"shareChange"`
	// From ai-berkshire's quality-screen ("去劣" rules); warnings only, never fail L1.
	InterestCover *float64 `json:"interestCover,omitempty"` // latest operating income ÷ interest expense
	OCFToNI       *float64 `json:"ocfToNi,omitempty"`       // 5-year Σ operating cash flow ÷ Σ net income
	Score         float64  `json:"score"`
}

type Point struct {
	OwnerMultiple  *float64 `json:"ownerMultiple,omitempty"`
	Date           string   `json:"date"`
	Price          float64  `json:"price"`
	Multiple       *float64 `json:"multiple,omitempty"`
	ReportedCapUSD float64  `json:"reportedCapUsd,omitempty"` // observed month-end value; absent for price estimates
}

type Valuation struct {
	OwnerMedian        *float64 `json:"ownerMedian,omitempty"`
	OwnerPercentile    *float64 `json:"ownerPercentile,omitempty"`
	OwnerMultiple      *float64 `json:"ownerMultiple,omitempty"`
	DownsidePrice      *float64 `json:"downsidePrice,omitempty"`
	TroughMultiple     float64  `json:"troughMultiple,omitempty"`
	MaxTargetMultiple  float64  `json:"maxTargetMultiple,omitempty"`
	CashCredit         float64  `json:"cashCredit"` // USD, signed
	ReserveRate        float64  `json:"reserveRate"`
	CashFactor         float64  `json:"cashFactor"`
	AnchorCut          bool     `json:"anchorCut"`
	Price              float64  `json:"price"`
	High5y             float64  `json:"high5y"`
	Drawdown           float64  `json:"drawdown"`
	MarketCapUSD       float64  `json:"marketCapUsd"`
	MarketCapEstimated bool     `json:"marketCapEstimated"`
	MarketCapBasis     string   `json:"marketCapBasis,omitempty"`
	NormFCFUSD         float64  `json:"normFcfUsd"`
	FCFYield           *float64 `json:"fcfYield"`
	Multiple           *float64 `json:"multiple"`
	Percentile         *float64 `json:"percentile"`
	Median             *float64 `json:"median"`
	P10                *float64 `json:"p10"`
	Target             *float64 `json:"target"`
	Upside             *float64 `json:"upside"`
	Downside           *float64 `json:"downside"`
	Convexity          *float64 `json:"convexity"`
	HistoryMonths      int      `json:"historyMonths"`
	FCFRetention       *float64 `json:"fcfRetention"`
	LatestFCFvsAvg     *float64 `json:"latestFcfVsAvg"`
	RevenueRetention   *float64 `json:"revenueRetention"`
	FCFChangeSinceHigh *float64 `json:"fcfChangeSinceHigh"`
	Basis              string   `json:"basis"` // which period "latest" refers to, e.g. "TTM 截至 2026-08-28"
	Series             []Point  `json:"series"`
}

// Market is the per-company market data; nil fields mean the source returned nothing.
type Market struct {
	Daily      *yahoo.Chart
	Chart      *yahoo.Chart
	MarketCaps yahoo.MarketCaps
	Profile    *yahoo.Profile
	FX         []yahoo.Bar // monthly reporting-currency units per USD; nil for USD reporters
	FXSpot     float64     // the latest rate (Yahoo's current quote); 0 when unknown
	Errors     []string
}

type MarketQuote struct {
	Price        float64          `json:"price"`
	Date         string           `json:"date"`
	Cap          float64          `json:"marketCapUsd,omitempty"`
	CapEstimated bool             `json:"marketCapEstimated,omitempty"`
	High         float64          `json:"high5y,omitempty"`
	Drawdown     *float64         `json:"drawdown,omitempty"`
	SMA          map[int]*float64 `json:"sma,omitempty"`
}

func QuoteFrom(m *Market, now time.Time) *MarketQuote {
	if m == nil {
		return nil
	}
	q := &MarketQuote{}
	if m.Daily != nil {
		ds := trend.Build(m.Daily, now).Daily.Points
		if len(ds) > 0 {
			last := ds[len(ds)-1]
			q.Price, q.Date, q.SMA = last.Close, last.Date, last.SMA
		}
	}
	if ch := m.Chart; ch != nil {
		if ch.Price > 0 && (q.Price == 0 || (ch.PriceDate != "" && ch.PriceDate > q.Date)) {
			// Only the source quote timestamp identifies a trading day. Monthly
			// bar timestamps can be month starts or a synthetic last point.
			q.Price, q.Date, q.SMA = ch.Price, ch.PriceDate, nil
		}
	}
	if ch := m.Chart; ch != nil && len(ch.Bars) > 1 {
		cutoff := now.AddDate(-5, 0, 0).Format(time.DateOnly)
		for i, b := range ch.Bars {
			if lastInMonth(ch.Bars, i) && b.Date >= cutoff {
				q.High = math.Max(q.High, b.Close)
			}
		}
		q.High = math.Max(q.High, q.Price)
		if q.High > 0 && q.Price > 0 {
			q.Drawdown = model.F(q.Price/q.High - 1)
		}
		if cap := m.MarketCaps.Latest; cap != nil {
			if base := priceAt(ch.Bars, cap.AsOf); base > 0 {
				q.Cap = cap.Value * q.Price / base
			}
		}
	}
	if q.Cap == 0 && m.MarketCaps.Latest != nil {
		q.Cap = m.MarketCaps.Latest.Value
	}
	if q.Price <= 0 && q.Cap <= 0 {
		return nil
	}
	return q
}

// CompanyQuote supplements an absent cap only when the 20-F explicitly links
// the listed ADS to ordinary shares. Keep estimates out of reported history.
func CompanyQuote(c *model.Company, m *Market, now time.Time) *MarketQuote {
	q := QuoteFrom(m, now)
	if q != nil && q.Cap == 0 && q.Price > 0 {
		if count, _ := adsCount(c, m.Chart, q.Date); count > 0 {
			q.Cap, q.CapEstimated = q.Price*count, true
		}
	}
	return q
}

func adsCount(c *model.Company, ch *yahoo.Chart, date string) (float64, string) {
	if ch == nil || ch.Currency != "USD" || len(c.Years) == 0 {
		return 0, ""
	}
	fy := c.Years[len(c.Years)-1]
	s := fy.ShareComparison
	if s == nil || s.Accession == "" || s.Basis != "outstanding" || s.CurrentEnd != fy.End || s.Current <= 0 || s.OrdinaryPerADS <= 0 {
		return 0, ""
	}
	// A stale, undated or pre-filing quote cannot establish a current cap.
	asOf, err := time.Parse(time.DateOnly, date)
	reports := c.CashHistory[fy.End]
	if err != nil || len(reports) != 1 || fy.End < asOf.AddDate(0, -18, 0).Format(time.DateOnly) {
		return 0, ""
	}
	if filed, err := time.Parse(time.DateOnly, reports[0].Filed); err != nil || filed.After(asOf) || reports[0].Filed < fy.End {
		return 0, ""
	}
	count := s.Current / s.OrdinaryPerADS
	if !(count > 0) || math.IsInf(count, 0) {
		return 0, ""
	}
	return count, fmt.Sprintf("SEC 20-F（%s）期末在外普通股 %.0f 股 ÷ %g 股/ADS × 美股价格", fy.End, s.Current, s.OrdinaryPerADS)
}

func (e *Evaluation) CurrentPrice() float64 {
	if e.Quote != nil && e.Quote.Price > 0 {
		return e.Quote.Price
	}
	if e.Valuation != nil {
		return e.Valuation.Price
	}
	return 0
}

type Evaluation struct {
	Quote      *MarketQuote `json:"quote,omitempty"`
	FilingHash string       `json:"filingHash,omitempty"`
	SnapshotID string       `json:"snapshotId,omitempty"`
	model.Company
	Sector    string     `json:"sector"`
	Industry  string     `json:"industry"`
	Quality   *Quality   `json:"quality"`
	Valuation *Valuation `json:"valuation,omitempty"`
	Checks    []Check    `json:"checks"`
	Stage     int        `json:"stage"` // number of consecutive layers passed (0-3)
	Score     float64    `json:"score"`
	Hints     []Hint     `json:"hints"`
	Notes     []string   `json:"notes"` // data caveats
	Analysis  *Analysis  `json:"analysis,omitempty"`
	// FX: reporting-currency units per USD used for today's valuation (the latest rate);
	// 0 for USD reporters. The P/FCF history uses each period's own rate.
	FX float64 `json:"fx,omitempty"`
}

// Seal computes both FilingHash (financial facts only, stable across price refreshes)
// and SnapshotID (complete persisted evaluation including market quote and peer hints).
func (e *Evaluation) Seal() error {
	e.FilingHash = e.Company.FilingHash()
	e.SnapshotID = ""
	raw, err := json.Marshal(e)
	if err == nil {
		e.SnapshotID = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	return err
}

// HasSnapshot reports whether this evaluation was produced with a sealed financial identity.
func (e *Evaluation) HasSnapshot() bool {
	return e != nil && (e.FilingHash != "" || e.SnapshotID != "")
}

// Evaluate runs layer 1 always, and layers 2-3 when market data is supplied.
func Evaluate(c *model.Company, m *Market, cfg config.Config, now time.Time) *Evaluation {
	e := &Evaluation{Company: *c}
	if issue := c.Latest().DataIssue; issue != "" {
		e.TTM = slices.Clone(c.TTM)
		if len(e.TTM) > 0 {
			e.TTM[len(e.TTM)-1].FCF = nil
			e.TTM[len(e.TTM)-1].Capex = nil
		}
		e.Notes = []string{issue}
		c = &e.Company

	}
	e.FilingHash = c.FilingHash()
	e.Quality, e.Checks = quality(c, cfg.Quality, now)
	if y := c.Years[len(c.Years)-1]; y.CapexAccession != "" {
		e.Notes = append(e.Notes, "年度资本开支取自 SEC 20-F 原文的设备、软件及无形资产购置合计（申报号 "+y.CapexAccession+"）。")
	}
	if t := c.TTM; len(t) > 0 && t[len(t)-1].Source == "yahoo" {
		e.Notes = append(e.Notes, "该公司不披露美股季报（10-Q），最新滚动 12 个月数据（截至 "+t[len(t)-1].End+"）由 Yahoo 近 4 季加总，与年报审计口径可能略有出入")
	}
	if latest := c.Latest(); len(c.TTM) == 0 && latest.End < now.AddDate(0, -6, 0).Format(time.DateOnly) {
		e.Notes = append(e.Notes, "估值采用截至 "+latest.End+" 的年报，未纳入此后的季度变化。")
	}
	if latest := c.Latest(); latest.CapexImputed {
		e.Notes = append(e.Notes, "近 12 个月未单独披露资本开支，自由现金流按历史常态的「资本开支 ÷ 收入」比例估算")
	} else if latest.Capex == nil && latest.DataIssue == "" {
		e.Notes = append(e.Notes, "财报未单列资本开支科目，自由现金流暂按经营现金流计（可能偏乐观）")
	}
	if m != nil {
		e.Notes = append(e.Notes, m.Errors...)
		if m.Profile != nil {
			e.Sector, e.Industry = m.Profile.Sector, m.Profile.Industry
		}
		e.Quote = CompanyQuote(c, m, now)
		var notes []string
		if c.Latest().DataIssue == "" {
			e.Valuation, notes = valuation(c, m, cfg.Convexity, now)
		}
		e.Notes = append(e.Notes, notes...)
		if v := e.Valuation; v != nil && stage(e.Checks, false) == 0 {
			v.Target, v.Upside, v.Convexity = nil, nil, nil
		}
		e.Checks = append(e.Checks, dislocation(e, m, cfg.Dislocation, notes)...)
		e.Checks = append(e.Checks, convexity(e.Valuation, cfg.Convexity)...)
	}
	fx := 1.0
	if c.Currency != "USD" {
		fx = 0
		if m != nil {
			fx = spotFX(m, c.Latest().End)
		}
		e.FX = fx
	}
	e.Analysis = analyze(c, e.Valuation, fx)
	if e.Valuation == nil && e.Quote != nil && e.Quote.Cap > 0 && fx > 0 {
		e.Analysis.ZScore = altman(c.Latest(), e.Quote.Cap*fx)
	}
	e.Stage = stage(e.Checks, m != nil)
	if e.Stage == 0 && e.Analysis.Value != nil {
		e.Analysis.Value.Median = nil
	}
	e.Score = e.Quality.Score * 0.5
	if v := e.Valuation; v != nil && v.Convexity != nil {
		e.Score += 5 * math.Min(*v.Convexity, 10)
	}
	e.Hints = hints(e)
	return e
}

// RefreshAnalysis recomputes the detail-page professional metrics from e.Company,
// e.Valuation and e.FX without altering screening stage, score or snapshot identity.
func RefreshAnalysis(e *Evaluation) {
	if e == nil || len(e.Years) == 0 {
		return
	}
	fx := e.FX
	if e.Currency == "USD" {
		fx = 1.0
	}
	e.Analysis = analyze(&e.Company, e.Valuation, fx)
	if e.Valuation == nil && e.Quote != nil && e.Quote.Cap > 0 && fx > 0 {
		e.Analysis.ZScore = altman(e.Company.Latest(), e.Quote.Cap*fx)
	}
	if e.Stage == 0 && e.Analysis.Value != nil {
		e.Analysis.Value.Median = nil
	}
}

func stage(checks []Check, hasMarket bool) int {
	maxLayer := 1
	if hasMarket {
		maxLayer = 3
	}
	for layer := 1; layer <= maxLayer; layer++ {
		for _, c := range checks {
			if c.Layer == layer && !c.Pass {
				return layer - 1
			}
		}
	}
	return maxLayer
}

// ---------- Layer 1: quality ----------

func quality(c *model.Company, r config.Quality, now time.Time) (*Quality, []Check) {
	ys := lastN(c.Years, 5)
	q := &Quality{Years: len(c.Years)}
	var fcfM, gm, opm, roic []float64
	for _, y := range ys {
		if y.FCF != nil && *y.FCF > 0 {
			q.FCFPositive5++
		}
		if y.Revenue == nil || *y.Revenue <= 0 {
			continue
		}
		if y.FCF != nil {
			fcfM = append(fcfM, *y.FCF / *y.Revenue)
		}
		if y.GrossProfit != nil {
			gm = append(gm, *y.GrossProfit / *y.Revenue)
		}
		if y.OpIncome != nil {
			opm = append(opm, *y.OpIncome / *y.Revenue)
			if y.Equity != nil && y.Cash != nil && y.Debt != nil {
				if ic := *y.Equity + *y.Debt - *y.Cash; ic > 0 {
					roic = append(roic, *y.OpIncome*(1-taxRate)/ic)
				}
			}
		}
	}
	q.FCFMargin, q.GrossMargin, q.OpMargin, q.ROIC = median(fcfM), median(gm), median(opm), median(roic)
	q.GrossMarginStd, q.OpMarginStd = stdev(gm), stdev(opm)

	first, last := ys[0], ys[len(ys)-1]
	q.RevenueCAGR = cagr(first.Revenue, last.Revenue, first.End, last.End)
	bs := c.Latest() // balance sheet as of the latest filing (10-Q when available)
	if bs.Debt != nil && bs.Cash != nil {
		netDebt := *bs.Debt - *bs.Cash
		q.NetCash = netDebt <= 0
		if avg := meanFCF(c.Recent()); avg > 0 {
			q.NetDebtToFCF = model.F(netDebt / avg)
		}
	} else if floor := netCashFloor(bs); floor != nil {
		q.NetCash, q.NetCashFloor = true, floor
	}
	if first.Shares != nil && last.Shares != nil && *first.Shares > 0 {
		// Unrestated pre-split counts show up as huge jumps; treat those as unknown.
		if ch := *last.Shares / *first.Shares - 1; ch > -0.45 && ch < 0.8 {
			q.ShareChange = model.F(ch)
		}
	}
	q.InterestCover, q.OCFToNI = interestCover(c), ocfToNI(ys)
	q.Score = qualityScore(q)

	end, _ := time.Parse(time.DateOnly, c.Latest().End)
	stale := now.AddDate(0, -r.MaxStaleMonths, 0)
	checks := []Check{
		{1, "年报数据年数", q.Years >= r.MinYears, fmt.Sprintf("%d 年", q.Years), fmt.Sprintf("≥ %d", r.MinYears), false, false},
		{1, "数据新鲜度", end.After(stale), latestLabel(c), fmt.Sprintf("近 %d 个月内", r.MaxStaleMonths), false, false},
		{1, "近5年FCF为正", q.FCFPositive5 >= r.MinFCFPositive5, fmt.Sprintf("%d/%d 年", q.FCFPositive5, len(ys)), fmt.Sprintf("≥ %d 年", r.MinFCFPositive5), q.FCFPositive5 == r.MinFCFPositive5, false},
		{1, "FCF利润率(中位)", atLeast(q.FCFMargin, r.MinFCFMargin), pctAgainst(q.FCFMargin, r.MinFCFMargin, "—"), "≥ " + pctLimit(r.MinFCFMargin), near(q.FCFMargin, r.MinFCFMargin, true), false},
		{1, "营业利润率(中位)", q.OpMargin == nil || atLeast(q.OpMargin, r.MinOpMargin), pctAgainst(q.OpMargin, r.MinOpMargin, "未披露(不判)"), "≥ " + pctLimit(r.MinOpMargin), near(q.OpMargin, r.MinOpMargin, true), false},
		{1, "收入5年复合增速", q.RevenueCAGR == nil || atLeast(q.RevenueCAGR, r.MinRevenueCAGR), pctAgainst(q.RevenueCAGR, r.MinRevenueCAGR, "未知(不判)"), "≥ " + pctLimit(r.MinRevenueCAGR), near(q.RevenueCAGR, r.MinRevenueCAGR, true), false},
		{1, "净债务/平均FCF", q.NetCash || atMost(q.NetDebtToFCF, r.MaxNetDebtToFCF), netDebtText(q, bs), fmt.Sprintf("≤ %gx", r.MaxNetDebtToFCF), !q.NetCash && near(q.NetDebtToFCF, r.MaxNetDebtToFCF, false), false},
		{1, "质量分", atLeast(&q.Score, r.MinScore), scoreText(q.Score, r.MinScore), fmt.Sprintf("≥ %g", r.MinScore), near(&q.Score, r.MinScore, true), false},
	}
	checks = append(checks, trendChecks(c, q)...)
	return q, append(checks, weedChecks(q)...)
}

// "去劣" warnings, adapted from the quality-screen skill of ai-berkshire (MIT,
// github.com/xbtlin/ai-berkshire): signs of a business that isn't first-rate. Like the
// trend checks they only warn; several of its other rules are already L1 rules here.
const (
	minInterestCover = 2.0  // operating income ÷ interest expense
	minOCFToNI       = 0.7  // 5-year cash conversion of profit
	minGrossMargin   = 0.15 // long-run gross margin: below this, little pricing power
)

func weedChecks(q *Quality) []Check {
	var out []Check
	if v := q.InterestCover; v != nil {
		out = append(out, Check{Layer: 1, Name: "预警：利息保障（近 3 期中位）", Pass: true, Value: fmt.Sprintf("%.1fx", *v),
			Rule: fmt.Sprintf("≥ %.0fx（仅预警）", minInterestCover), Warn: *v < minInterestCover})
	}
	if v := q.OCFToNI; v != nil {
		out = append(out, Check{Layer: 1, Name: "预警：5 年经营现金流 ÷ 净利润", Pass: true, Value: fmt.Sprintf("%.2f", *v),
			Rule: fmt.Sprintf("≥ %.1f（仅预警）", minOCFToNI), Warn: *v < minOCFToNI})
	}
	if v := q.GrossMargin; v != nil {
		out = append(out, Check{Layer: 1, Name: "预警：5 年毛利率中位", Pass: true, Value: pct(v),
			Rule: fmt.Sprintf("≥ %.0f%%（仅预警）", minGrossMargin*100), Warn: *v < minGrossMargin})
	}
	return out
}

// interestCover: the median of operating income ÷ interest expense over the three latest
// 12-month periods (fiscal years when the TTM periods lack interest), so a one-off
// impairment in one period doesn't read as a debt problem.
func interestCover(c *model.Company) *float64 {
	cover := func(ys []model.Year) []float64 {
		var xs []float64
		for _, y := range ys {
			if y.OpIncome != nil && y.Interest != nil && *y.Interest > 0 {
				xs = append(xs, *y.OpIncome / *y.Interest)
			}
		}
		return xs
	}
	xs := cover(c.Recent())
	if len(xs) < 2 {
		xs = cover(lastN(c.Years, 3))
	}
	if len(xs) < 2 {
		return nil
	}
	return median(xs)
}

// ocfToNI: Σ OCF ÷ Σ net income over the years with both; unknown with fewer than 3 such
// years or a non-positive total profit (loss years are judged by the FCF rules instead).
func ocfToNI(ys []model.Year) *float64 {
	var ocf, ni float64
	n := 0
	for _, y := range ys {
		if y.OCF != nil && y.NetIncome != nil {
			ocf, ni, n = ocf+*y.OCF, ni+*y.NetIncome, n+1
		}
	}
	if n < 3 || ni <= 0 {
		return nil
	}
	return model.F(ocf / ni)
}

// scoreText shows one decimal near the threshold, so 49.6 doesn't read as "50, needs ≥ 50".
func scoreText(s, min float64) string {
	if math.Abs(s-min) < 1 {
		return fmt.Sprintf("%.1f", s)
	}
	return fmt.Sprintf("%.0f", s)
}

// Trend warnings (never fail L1): the latest 12 months against the 5-year history that L1
// judged. History can pass while the business is turning down.
const (
	grossMarginDrop = 0.03 // pp below the 5-year median
	fcfMarginDrop   = 0.05
	revenueSlowdown = 0.5 // latest growth below this share of the 5-year CAGR
	minCAGRForSlow  = 0.05
)

func trendChecks(c *model.Company, q *Quality) []Check {
	r := c.Recent()
	last := r[len(r)-1]
	label := "最近 12 个月"
	if last.TTM {
		label = "TTM"
	}
	if last.Revenue == nil || *last.Revenue <= 0 {
		return nil
	}
	var out []Check
	margin := func(name string, num, med *float64, drop float64) {
		if num == nil || med == nil {
			return
		}
		cur := *num / *last.Revenue
		d := cur - *med
		out = append(out, Check{Layer: 1, Name: "趋势：" + label + " " + name + " − 5 年中位", Pass: true,
			Value: fmt.Sprintf("%.1f%% → %.1f%%（%+.1fpp）", *med*100, cur*100, d*100),
			Rule:  fmt.Sprintf("跌幅 ≤ %.0fpp（预警，不淘汰）", drop*100), Warn: d < -drop})
	}
	margin("毛利率", last.GrossProfit, q.GrossMargin, grossMarginDrop)
	if g := latestGrowth(c); g != nil && q.RevenueCAGR != nil && *q.RevenueCAGR >= minCAGRForSlow {
		out = append(out, Check{Layer: 1, Name: "趋势：最近一年收入增速 vs 5 年年均", Pass: true,
			Value: fmt.Sprintf("%.1f%% → %.1f%%", *q.RevenueCAGR*100, *g*100),
			Rule:  fmt.Sprintf("≥ 年均的 %.0f%%（预警，不淘汰）", revenueSlowdown*100), Warn: *g < *q.RevenueCAGR*revenueSlowdown})
	}
	margin("营业利润率", last.OpIncome, q.OpMargin, opMarginDrop)
	margin("FCF 利润率", last.FCF, q.FCFMargin, fcfMarginDrop)
	return out
}

// Use comparable fiscal dates even when a feed has skipped a year or contains a single TTM.
func priorFiscalYear(c *model.Company, y model.Year) *model.Year {
	end, err := time.Parse(time.DateOnly, y.End)
	if err != nil {
		return nil
	}
	target := end.AddDate(-1, 0, 0)
	from, to := target.AddDate(0, 0, -10).Format(time.DateOnly), target.AddDate(0, 0, 10).Format(time.DateOnly)
	find := func(ys []model.Year) *model.Year {
		for i := len(ys) - 1; i >= 0; i-- {
			if ys[i].End >= from && ys[i].End <= to {
				return &ys[i]
			}
		}
		return nil
	}
	if y.TTM {
		if prior := find(c.TTM); prior != nil {
			return prior
		}
	}
	return find(c.Years)
}

func revenueGrowth(y, prior *model.Year) *float64 {
	base := y.PriorRevenue
	if base == nil && prior != nil {
		base = prior.Revenue
	}
	return sub(div(y.Revenue, positive(base)), model.F(1))
}

func latestGrowth(c *model.Company) *float64 {
	y := c.Latest()
	return revenueGrowth(&y, priorFiscalYear(c, y))
}

func cagr(first, last *float64, start, end string) *float64 {
	a, errA := time.Parse(time.DateOnly, start)
	b, errB := time.Parse(time.DateOnly, end)
	if errA != nil || errB != nil || !b.After(a) || positive(first) == nil || positive(last) == nil {
		return nil
	}
	years := b.Sub(a).Hours() / (24 * 365.2425)
	return model.F(math.Pow(*last / *first, 1/years) - 1)
}

// qualityScore (0-100). ROIC and gross-margin level/stability stand in for a moat:
// a moat is invisible, but it leaves high and steady returns behind.
func qualityScore(q *Quality) float64 {
	s := 0.0
	s += valueOr(q.ROIC, func(v float64) float64 { return lin(v, 0.05, 0.25, 30) }, 10)
	s += valueOr(q.GrossMargin, func(v float64) float64 { return lin(v, 0.20, 0.60, 20) }, 8)
	std := q.GrossMarginStd
	if std == nil {
		std = q.OpMarginStd
	}
	s += valueOr(std, func(v float64) float64 { return lin(v, 0.10, 0.02, 15) }, 5)
	s += map[int]float64{5: 15, 4: 8}[q.FCFPositive5]
	s += valueOr(q.RevenueCAGR, func(v float64) float64 { return lin(v, -0.03, 0.10, 10) }, 3)
	switch {
	case q.NetCash:
		s += 10
	case q.NetDebtToFCF == nil:
	case *q.NetDebtToFCF <= 1:
		s += 7
	case *q.NetDebtToFCF <= 2:
		s += 5
	case *q.NetDebtToFCF <= 3:
		s += 3
	}
	return s
}

func ownerFCF(y model.Year) *float64 {
	if y.OCF == nil || y.Capex == nil || y.CapexImputed || y.SBC == nil {
		return nil
	}
	return model.F(*y.OCF - *y.Capex - *y.SBC)
}

// Interest-bearing debt is bounded above by total liabilities on the same
// consolidated balance sheet. This proves the sign, never an exact debt or ratio.
func netCashFloor(y model.Year) *float64 {
	if y.Debt != nil || y.Cash == nil || y.Liabilities == nil || y.CashIncludesRestricted {
		return nil
	}
	cash, total := *y.Cash, *y.Liabilities
	if !(cash > 0 && total >= 0 && cash >= total) || math.IsInf(cash, 0) ||
		y.Assets != nil && *y.Assets < cash || y.CurLiab != nil && *y.CurLiab > total ||
		y.ShortInvestments != nil && (*y.ShortInvestments < 0 || *y.ShortInvestments > cash) {
		return nil
	}
	return model.F(cash - total)
}

// ---------- Valuation history ----------

func valuation(c *model.Company, m *Market, r config.Convexity, now time.Time) (*Valuation, []string) {
	ch := m.Chart
	if ch == nil || ch.Price <= 0 {
		return nil, []string{"缺少有效价格"}
	}
	if len(ch.Bars) < 24 {
		return nil, []string{"历史行情不足 24 个月，无法估值"}
	}
	if c.Currency != "USD" && len(m.FX) == 0 && m.FXSpot <= 0 {
		return nil, []string{"缺少 " + c.Currency + " 汇率，无法估值"}
	}
	var notes []string
	v := &Valuation{Price: ch.Price, TroughMultiple: r.TroughMultiple, MaxTargetMultiple: r.MaxTargetMultiple}
	if v.TroughMultiple <= 0 { // configurations predating the adjustable stress multiple
		v.TroughMultiple = config.Default().Convexity.TroughMultiple
	}

	if cap := m.MarketCaps.Latest; cap != nil {
		v.MarketCapUSD = cap.Value * ch.Price / priceAt(ch.Bars, cap.AsOf)
	} else if count, basis := adsCount(c, ch, ch.PriceDate); count > 0 {
		v.MarketCapUSD, v.MarketCapEstimated, v.MarketCapBasis = ch.Price*count, true, basis
		notes = append(notes, "市值按 "+basis+" 估算，股本或换股比例变化可能影响结果。")
	} else if last := c.Years[len(c.Years)-1]; c.Currency == "USD" && last.Shares != nil {
		v.MarketCapUSD, v.MarketCapEstimated = ch.Price**last.Shares, true
		v.MarketCapBasis = "股价 × SEC 稀释股数"
		notes = append(notes, "市值为 价格×SEC稀释股数 估算")
	} else {
		return nil, []string{"已有股价，市值和美股对应股数待核验"}
	}

	// The P/FCF history converts each year's FCF at that year's rate (the price then was in
	// that day's dollars); today's valuation converts at the latest rate.
	spot := 1.0
	if c.Currency != "USD" {
		spot = spotFX(m, c.Latest().End)
	}
	if v.MarketCapUSD <= 0 || math.IsInf(v.MarketCapUSD, 0) || math.IsNaN(v.MarketCapUSD) || spot <= 0 {
		return nil, []string{"市值或汇率无效，无法估值"}
	}
	recent := c.Recent()
	for _, y := range recent {
		if y.FCF == nil {
			return nil, []string{"近期自由现金流缺失，无法估值"}
		}
	}
	latestYear := recent[len(recent)-1]
	normLocal, cut := conservativeFCF(meanFCF(recent), *latestYear.FCF)
	v.AnchorCut = cut
	years := cashYears(c, m.FX)
	if len(c.CashHistory) == 0 {
		notes = append(notes, "旧快照缺少 SEC 披露日期，历史估值按财年结束后 100 天估算。更新财报后可按实际披露日期计算。")
	}
	cutoff5y := now.AddDate(-5, 0, 0).Format(time.DateOnly)
	v.High5y = ch.Price
	highFCF := normLocal
	history := make([]float64, 0, len(ch.Bars))
	ownerHistory := make([]float64, 0, len(ch.Bars))
	v.Series = make([]Point, 0, len(ch.Bars))
	reportedMonths, estimatedMonths := 0, 0
	for i, b := range ch.Bars {
		if !lastInMonth(ch.Bars, i) {
			continue
		}
		if i == len(ch.Bars)-1 {
			v.Series = append(v.Series, Point{Date: b.Date, Price: ch.Price})
			break
		}
		month := b.Date[:7]
		basis := historicalBasis(years, month)
		if b.Date >= cutoff5y && b.Close > v.High5y {
			v.High5y, highFCF = b.Close, basis.local
		}
		p := Point{Date: b.Date, Price: b.Close}
		if basis.usd > 0 {
			if basis.imputed {
				estimatedMonths++
			}
			cap := v.MarketCapUSD * b.Close / ch.Price
			if reported := m.MarketCaps.ByMonth[month]; reported > 0 {
				cap = reported
				p.ReportedCapUSD = reported
				reportedMonths++
			}
			p.Multiple = model.F(cap / basis.usd)
			history = append(history, *p.Multiple)
			if basis.ownerUSD > 0 {
				p.OwnerMultiple = model.F(cap / basis.ownerUSD)
				ownerHistory = append(ownerHistory, *p.OwnerMultiple)
			}
		}
		v.Series = append(v.Series, p)
	}
	if len(ownerHistory) >= minHistoryMonths {
		slices.Sort(ownerHistory)
		v.OwnerMedian = model.F(quantile(ownerHistory, 0.5))
	}
	v.Drawdown = ch.Price/v.High5y - 1
	v.HistoryMonths = len(history)
	if estimatedMonths > 0 {
		notes = append(notes, fmt.Sprintf("历史 P/FCF 共 %d 个月，其中 %d 个月包含估算的资本开支。", len(history), estimatedMonths))
	}
	if v.HistoryMonths > reportedMonths {
		notes = append(notes, fmt.Sprintf("历史 P/FCF：%d 个月采用 Yahoo 月末市值，%d 个月按当前市值与拆股复权股价倒推。倒推月份可能受回购、增发或 ADR 换股比例变化影响。", reportedMonths, v.HistoryMonths-reportedMonths))
	}
	v.ReserveRate = 0.03
	if m.Profile != nil {
		industry := strings.ToLower(m.Profile.Industry + " " + m.Profile.Sector)
		switch {
		case strings.Contains(industry, "software"):
			v.ReserveRate = 0.02
		case strings.Contains(industry, "retail"), strings.Contains(industry, "manufactur"), strings.Contains(industry, "industrial"):
			v.ReserveRate = 0.05
		}
	}
	v.CashFactor = 0.5
	if slices.Contains(r.ReviewedCashAllocators, c.Ticker) && len(c.Years) >= 3 && c.Currency != "CNY" && c.Currency != "HKD" {
		covered := true
		for _, year := range lastN(c.Years, 3) {
			f := ownerFCF(year)
			if f == nil || *f <= 0 || year.Dividends == nil || year.Buyback == nil || *f < *year.Dividends+*year.Buyback {
				covered = false
				break
			}
		}
		if covered {
			v.CashFactor = 0.8
		}
	}
	if latestYear.CashStress {
		v.CashFactor = 0
	}
	if latestYear.Debt != nil {
		credit := -*latestYear.Debt
		if latestYear.Revenue != nil && latestYear.Cash != nil {
			// Yahoo's CashCashEquivalentsAndShortTermInvestments already excludes RestrictedCash.
			restricted := orZero(latestYear.RestrictedCash)
			if latestYear.Source == "yahoo" {
				restricted = 0
			}
			credit += math.Max(0, *latestYear.Cash-v.ReserveRate**latestYear.Revenue-restricted-orZero(latestYear.Minority))
		}
		if credit > 0 {
			credit *= v.CashFactor
		}
		v.CashCredit = credit / spot
	} else if floor := netCashFloor(latestYear); floor != nil && latestYear.Revenue != nil && *latestYear.Revenue > 0 {
		credit := *floor - v.ReserveRate**latestYear.Revenue - math.Max(0, orZero(latestYear.Minority))
		v.CashCredit = math.Max(0, credit) * v.CashFactor / spot
		notes = append(notes, "有息债务未单列，按现金及短投减全部负债计算净现金下限，再扣除营运留存、少数股东权益并折价。")
	}
	if f := ownerFCF(latestYear); f != nil && *f > 0 {
		v.OwnerMultiple = model.F(v.MarketCapUSD * spot / *f)
		if v.OwnerMedian != nil {
			n := 0
			for _, multiple := range ownerHistory {
				if multiple <= *v.OwnerMultiple {
					n++
				}
			}
			v.OwnerPercentile = model.F(float64(n) / float64(len(ownerHistory)))
		}
	}
	if len(v.Series) > 0 {
		v.Series[len(v.Series)-1].OwnerMultiple = v.OwnerMultiple
	}
	var trough *float64
	for _, y := range lastN(c.Years, 3) {
		f := ownerFCF(y)
		if f == nil {
			trough = nil
			break
		}
		if trough == nil || *f < *trough {
			trough = f
		}
	}
	if trough != nil {
		if f := ownerFCF(latestYear); f != nil && *f < *trough {
			trough = f
		}
		v.DownsidePrice = model.F(math.Max(0, *trough) * v.TroughMultiple / spot / v.MarketCapUSD * v.Price)
		v.Downside = model.F(math.Min(0, *v.DownsidePrice/v.Price-1))
	}
	norm := normLocal / spot
	v.Basis = latestLabel(c)
	v.NormFCFUSD = norm
	v.FCFYield = model.F(norm / v.MarketCapUSD)
	if highFCF > 0 {
		v.FCFChangeSinceHigh = model.F(normLocal/highFCF - 1)
	}
	if norm > 0 {
		cur := v.MarketCapUSD / norm
		v.Multiple = &cur
		if n := len(v.Series); n > 0 {
			v.Series[n-1].Multiple = v.Multiple
		}
		if len(history) >= minHistoryMonths {
			slices.Sort(history)
			med, p10 := quantile(history, 0.5), quantile(history, 0.1)
			target := math.Min(med, v.MaxTargetMultiple)
			up := target/cur - 1
			v.Median, v.P10, v.Target = &med, &p10, &target
			v.Percentile = v.PercentileAtPrice(v.Price)
			v.Upside = &up
			if v.Downside != nil && *v.Downside < -thresholdEpsilon {
				v.Convexity = model.F(math.Max(0, up) / -*v.Downside)
			}
		} else {
			notes = append(notes, fmt.Sprintf("估值历史仅 %d 个月（需 ≥36），无法计算分位与凸性", len(history)))
		}
	}

	// "Recent" = the latest three 12-month periods (TTM when a 10-Q is out); "prior" = the
	// fiscal years that end before the earliest recent period begins.
	before := addDays(recent[0].End, -355)
	var older []model.Year
	for _, y := range c.Years {
		if y.End <= before {
			older = append(older, y)
		}
	}
	prior := lastN(older, 3)
	latest := recent[len(recent)-1]
	if len(prior) >= 2 {
		if p := meanFCF(prior); p > 0 {
			v.FCFRetention = model.F(meanFCF(recent) / p)
		}
	}
	if avg := meanFCF(recent); avg > 0 {
		v.LatestFCFvsAvg = model.F(*latest.FCF / avg)
	}
	best := 0.0
	for _, y := range recent {
		if y.Revenue != nil {
			best = math.Max(best, *y.Revenue)
		}
	}
	if last := latest.Revenue; last != nil && best > 0 {
		v.RevenueRetention = model.F(*last / best)
	}
	return v, notes
}

// ---------- Layer 2: dislocation ----------

func marketCapCheck(value, limit float64) Check {
	return Check{2, "市值", atLeast(&value, limit), money(value), "≥ " + moneyLimit(limit), near(&value, limit, true), false}
}

func drawdownCheck(value, limit float64) Check {
	return Check{2, "较5年高点回撤", atMost(&value, limit), pctAgainst(&value, limit, "—"),
		"≤ " + pctLimit(limit), near(&value, limit, false), false}
}

func dislocation(e *Evaluation, m *Market, r config.Dislocation, valuationNotes []string) []Check {
	v := e.Valuation
	sectorOK := !slices.Contains(r.ExcludeSectors, e.Sector)
	if m.Profile != nil && m.Profile.QuoteType != "" && m.Profile.QuoteType != "EQUITY" {
		sectorOK = false
	}
	checks := []Check{{2, "行业适用", sectorOK, orText(e.Sector, "未知"), "非金融/地产", false, false}}
	if v == nil {
		if e.Latest().DataIssue != "" {
			if q := e.Quote; q != nil {
				if q.Cap > 0 {
					checks = append(checks, marketCapCheck(q.Cap, r.MinMarketCapUSD))
				}
				if q.Drawdown != nil {
					checks = append(checks, drawdownCheck(*q.Drawdown, r.MaxDrawdown))
				}
			}
			return append(checks, Check{2, "FCF 估值", false, "待补全 CapEx", "需要可核验的连续四季资本开支", false, false})
		}
		reason := "估值条件不完整"
		if len(valuationNotes) > 0 {
			reason = valuationNotes[0]
		}
		return append(checks, Check{2, "估值数据", false, reason, "需要可核验的股价、市值、汇率与现金流", false, false})
	}
	fcfRet := v.FCFRetention == nil || atLeast(v.FCFRetention, r.MinFCFRetention)
	return append(checks,
		marketCapCheck(v.MarketCapUSD, r.MinMarketCapUSD),
		drawdownCheck(v.Drawdown, r.MaxDrawdown),
		Check{2, "P/FCF 历史分位", atMost(v.Percentile, r.MaxPercentile), pctAgainst(v.Percentile, r.MaxPercentile, "无有效分位"), "≤ " + pctLimit(r.MaxPercentile), near(v.Percentile, r.MaxPercentile, false), false},
		Check{2, "正常化FCF收益率", atLeast(v.FCFYield, r.MinFCFYield), pctAgainst(v.FCFYield, r.MinFCFYield, "—"), "≥ " + pctLimit(r.MinFCFYield), near(v.FCFYield, r.MinFCFYield, true), false},
		Check{2, "基本面未坏: FCF", fcfRet, pctAgainst(v.FCFRetention, r.MinFCFRetention, "无可比(不判)"), "近3年均值 ≥ 之前的 " + pctLimit(r.MinFCFRetention), nearIn(v.FCFRetention, r.MinFCFRetention, math.Abs(1-r.MinFCFRetention), true), false},
		Check{2, "基本面未坏: 最新年FCF", atLeast(v.LatestFCFvsAvg, r.MinLatestFCF), pctAgainst(v.LatestFCFvsAvg, r.MinLatestFCF, "—"), "≥ 近3年均值的 " + pctLimit(r.MinLatestFCF), near(v.LatestFCFvsAvg, r.MinLatestFCF, true), false},
		Check{2, "基本面未坏: 收入", atLeast(v.RevenueRetention, r.MinRevenueRetain), pctAgainst(v.RevenueRetention, r.MinRevenueRetain, "—"), "最新 ≥ 近3年最高的 " + pctLimit(r.MinRevenueRetain), nearIn(v.RevenueRetention, r.MinRevenueRetain, 1-r.MinRevenueRetain, true), false},
	)
}

// ---------- Layer 3: convexity ----------

func convexity(v *Valuation, r config.Convexity) []Check {
	if v == nil || v.Convexity == nil {
		reason := "缺少有效估值"
		switch {
		case v == nil:
		case v.Multiple == nil:
			reason = "常态 FCF 非正或缺失"
		case v.HistoryMonths < minHistoryMonths:
			reason = fmt.Sprintf("有效历史仅 %d 个月", v.HistoryMonths)
		case v.Upside == nil:
			reason = "未通过 L1"
		case v.Downside == nil:
			reason = "缺少可核验的股东现金流"
		default:
			reason = "压力价不低于现价，无法计算赔率"
		}
		return []Check{{3, "凸性", false, reason, "需通过 L1、至少 36 个月历史倍数及可量化的低谷股东现金流下行", false, false}}
	}
	return []Check{
		{3, "上行空间(估值修复)", atLeast(v.Upside, r.MinUpside), fmt.Sprintf("%s（%.1fx → %.1fx P/FCF）", pctAgainst(v.Upside, r.MinUpside, "—"), *v.Multiple, *v.Target), "≥ " + pctLimit(r.MinUpside), near(v.Upside, r.MinUpside, true), false},
		{3, "下行风险(低谷股东FCF)", atLeast(v.Downside, r.MaxDownside), pctAgainst(v.Downside, r.MaxDownside, "—"), fmt.Sprintf("≥ %s（低谷股东 FCF × %g）", pctLimit(r.MaxDownside), v.TroughMultiple), near(v.Downside, r.MaxDownside, true), false},
		{3, "凸性(上行÷下行)", atLeast(v.Convexity, r.MinRatio), fmt.Sprintf("%.1fx", *v.Convexity), fmt.Sprintf("≥ %gx", r.MinRatio), near(v.Convexity, r.MinRatio, true), false},
	}
}

// ---------- Layer 4 hints: the human decides external vs internal ----------

// opMarginDrop: the latest 12-month operating margin this far below the 5-year median is
// flagged as internal deterioration, even when the median still passes L1.
const opMarginDrop = 0.03

func hints(e *Evaluation) []Hint {
	var h []Hint
	switch e.Currency {
	case "USD":
	case "CNY", "HKD":
		h = append(h, Hint{"external", "中概及大中华区业务：估值常受政策周期、地缘博弈与跨市场情绪折价影响"})
	default:
		h = append(h, Hint{"external", "非美元财报（" + e.Currency + "）：股价可能叠加本国宏观情绪与汇率波动折价"})
	}
	growth := latestGrowth(&e.Company)
	if growth != nil && *growth < -0.05 {
		drop := -*growth
		h = append(h, Hint{"internal", "近 12 个月营收同比萎缩 " + pct(&drop)})
	}
	last := e.Company.Latest()
	if e.Quality.OpMargin != nil && last.OpIncome != nil && last.Revenue != nil && *last.Revenue > 0 {
		if cur := *last.OpIncome / *last.Revenue; cur-*e.Quality.OpMargin < -opMarginDrop {
			h = append(h, Hint{"internal", fmt.Sprintf("近期营业利润率降至 %.1f%%，较 5 年中位 %.1f%% 下滑 %.1f 个百分点",
				cur*100, *e.Quality.OpMargin*100, -(cur-*e.Quality.OpMargin)*100)})
		}
	}
	// Margins against the 5-year median use the latest 12 months, as the L1 trend checks do.
	if e.Quality.GrossMargin != nil && last.GrossProfit != nil && last.Revenue != nil && *last.Revenue > 0 {
		if cur := *last.GrossProfit / *last.Revenue; cur-*e.Quality.GrossMargin < -grossMarginDrop {
			h = append(h, Hint{"internal", fmt.Sprintf("近期毛利率降至 %.1f%%，较 5 年中位 %.1f%% 下滑 %.1f 个百分点",
				cur*100, *e.Quality.GrossMargin*100, -(cur-*e.Quality.GrossMargin)*100)})
		}
	}
	if g, cagr := growth, e.Quality.RevenueCAGR; g != nil && cagr != nil && *cagr >= minCAGRForSlow && *g < *cagr*revenueSlowdown && *g >= -0.05 { // a decline has its own hint above
		h = append(h, Hint{"internal", fmt.Sprintf("收入增速明显换挡：从 5 年年均 %.1f%% 放缓至近期 %.1f%%", *cagr*100, *g*100)})
	}
	if last.FCF != nil && *last.FCF < 0 {
		h = append(h, Hint{"internal", "近 12 个月自由现金流转负，造血失速"})
	} else if v := e.Valuation; v != nil && v.LatestFCFvsAvg != nil && *v.LatestFCFvsAvg < 0.7 {
		h = append(h, Hint{"internal", fmt.Sprintf("近期自由现金流缩水至近 3 年均值的 %s", pct(v.LatestFCFvsAvg))})
	}
	if v := e.Quality.InterestCover; v != nil && *v < minInterestCover {
		h = append(h, Hint{"internal", fmt.Sprintf("营业利润仅够覆盖 %.1f 倍利息（近 3 期中位），财务缓冲偏薄", *v)})
	}
	if v := e.Quality.OCFToNI; v != nil && *v < minOCFToNI {
		h = append(h, Hint{"internal", fmt.Sprintf("5 年经营现金流仅占账面净利的 %.0f%%，利润含金量偏弱", *v*100)})
	}
	if s := e.Quality.ShareChange; s != nil && *s > 0.10 {
		h = append(h, Hint{"internal", "过去 5 年加权平均股数累计增加（近似） " + pct(s)})
	}
	if v := e.Valuation; v != nil && v.FCFChangeSinceHigh != nil && v.Drawdown <= -0.25 && *v.FCFChangeSinceHigh >= 0 {
		dd := -v.Drawdown
		if *v.FCFChangeSinceHigh >= 0.01 {
			h = append(h, Hint{"positive", fmt.Sprintf("股价较 5 年高点回撤 %s，但常态自由现金流反比见顶时高 %.0f%%（价跌绩增）", pct(&dd), *v.FCFChangeSinceHigh*100)})
		} else {
			h = append(h, Hint{"positive", fmt.Sprintf("股价较 5 年高点深跌 %s，但常态自由现金流仍稳在见顶时水平（价跌绩稳）", pct(&dd))})
		}
	}
	return h
}

// AddPeerHints flags industries that fell together, which points to an external cause.
func AddPeerHints(evals []*Evaluation) {
	byIndustry := map[string][]float64{}
	for _, e := range evals {
		if e.Valuation != nil && e.Industry != "" {
			byIndustry[e.Industry] = append(byIndustry[e.Industry], e.Valuation.Drawdown)
		}
	}
	for _, e := range evals {
		dds := byIndustry[e.Industry]
		if e.Valuation == nil || len(dds) < 3 {
			continue
		}
		if med := *median(dds); med <= -0.25 {
			drop := -med
			e.Hints = append(e.Hints, Hint{"external", fmt.Sprintf("同行(%s)共 %d 家优质公司中位回撤 %s，属板块集体承压", e.Industry, len(dds), pct(&drop))})
		}
	}
}

// ---------- helpers ----------

func lastN(ys []model.Year, n int) []model.Year { return ys[max(0, len(ys)-n):] }

func meanFCF(ys []model.Year) float64 {
	xs := make([]float64, len(ys))
	for i, y := range ys {
		if y.FCF == nil {
			return 0
		}
		xs[i] = *y.FCF
	}
	return mean(xs)
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func median(xs []float64) *float64 {
	if len(xs) == 0 {
		return nil
	}
	return model.F(quantile(slices.Sorted(slices.Values(xs)), 0.5))
}

func quantile(sorted []float64, q float64) float64 {
	pos := q * float64(len(sorted)-1)
	lo := int(pos)
	if lo+1 >= len(sorted) {
		return sorted[lo]
	}
	return sorted[lo] + (sorted[lo+1]-sorted[lo])*(pos-float64(lo))
}

func stdev(xs []float64) *float64 {
	if len(xs) < 3 {
		return nil
	}
	m, s := mean(xs), 0.0
	for _, x := range xs {
		s += (x - m) * (x - m)
	}
	return model.F(math.Sqrt(s / float64(len(xs))))
}

// lin maps x linearly from [a,b] onto [0,pts], clamped; a > b rewards smaller x.
func lin(x, a, b, pts float64) float64 {
	return math.Max(0, math.Min(1, (x-a)/(b-a))) * pts
}

func valueOr(p *float64, f func(float64) float64, fallback float64) float64 {
	if p == nil {
		return fallback
	}
	return f(*p)
}

// Ratios such as 80/100 - 1 can land a few ULPs above an inclusive -20%
// limit. Compare unrounded values, allowing only floating-point noise.
const thresholdEpsilon = 1e-12

func atLeast(p *float64, min float64) bool { return p != nil && *p >= min-thresholdEpsilon }
func atMost(p *float64, max float64) bool  { return p != nil && *p <= max+thresholdEpsilon }

// spotFX: the rate for today's valuation – Yahoo's latest quote, else the latest monthly close,
// else (no history) the average around the latest period.
func spotFX(m *Market, end string) float64 {
	if m.FXSpot > 0 {
		return m.FXSpot
	}
	if n := len(m.FX); n > 0 && m.FX[n-1].Close > 0 {
		return m.FX[n-1].Close
	}
	return fxAt(m.FX, end)
}

func fxAt(fx []yahoo.Bar, end string) float64 {

	from := addDays(end, -365)
	var xs []float64
	for _, b := range fx {
		if b.Date > from && b.Date <= end {
			xs = append(xs, b.Close)
		}
	}
	if len(xs) == 0 { // No exchange rate known for this fiscal year.
		return 0
	}
	return mean(xs)
}

func priceAt(bars []yahoo.Bar, date string) float64 {
	p := bars[0].Close
	for _, b := range bars {
		if b.Date <= date {
			p = b.Close
		}
	}
	return p
}

func addDays(date string, days int) string {
	t, _ := time.Parse(time.DateOnly, date)
	return t.AddDate(0, 0, days).Format(time.DateOnly)
}

func pct(p *float64) string { return pctOr(p, "—") }

func pctOr(p *float64, missing string) string {
	if p == nil {
		return missing
	}
	return fmt.Sprintf("%.1f%%", *p*100)
}

// Keep ordinary limits as compact as before, preserving finer administrator
// settings and distinguishing values that would otherwise round to the limit.
func pctLimit(v float64) string {
	if math.Abs(v*1000-math.Round(v*1000)) < thresholdEpsilon {
		return pct(&v)
	}
	return fmt.Sprintf("%.12g%%", v*100)
}

func pctAgainst(v *float64, limit float64, missing string) string {
	if v != nil && math.Abs(*v-limit) < 0.0005 {
		return pctLimit(*v)
	}
	return pctOr(v, missing)
}

func compactUSD(v float64) (float64, string) {
	switch {
	case v >= 1e12:
		return v / 1e12, "T"
	case v >= 1e9:
		return v / 1e9, "B"
	case v >= 1e6:
		return v / 1e6, "M"
	default:
		return v, ""
	}
}

func moneyLimit(v float64) string {
	value, suffix := compactUSD(v)
	return fmt.Sprintf("$%.12g%s", value, suffix)
}

func money(v float64) string {
	value, suffix := compactUSD(v)
	return fmt.Sprintf("$%.2f%s", value, suffix)
}

func netDebtText(q *Quality, bs model.Year) string {
	if q.NetCashFloor != nil {
		return "净现金（现金及短投覆盖总负债，有息债务未单列）"
	}
	if q.NetCash {
		return "净现金"
	}
	if bs.DataIssue != "" {
		return "资本开支待核验"
	}
	if bs.Cash == nil {
		return "现金余额未披露"
	}
	if bs.Debt == nil {
		return "有息债务未单列，无法确认净债务"
	}
	if bs.FCF == nil {
		return "现金流数据缺失"
	}
	if q.NetDebtToFCF == nil {
		return "FCF≤0"
	}
	return fmt.Sprintf("%.1fx", *q.NetDebtToFCF)
}

func orText(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// latestLabel names the period the "latest" figures come from.
func latestLabel(c *model.Company) string {
	if len(c.TTM) > 0 {
		t := c.TTM[len(c.TTM)-1]
		if t.Source == "yahoo" {
			return "TTM 截至 " + t.End + "（Yahoo 季报汇总）"
		}
		return "TTM 截至 " + t.End
	}
	return "财年截至 " + c.Years[len(c.Years)-1].End
}
