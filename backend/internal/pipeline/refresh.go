package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/fetch"
	"stockscreener/internal/gateway"
	"stockscreener/internal/model"
	"stockscreener/internal/screen"
	"stockscreener/internal/sec"
	"stockscreener/internal/yahoo"
)

// ErrHasQuarterly: the company files 10-Q, so SEC already has its latest quarters.
var ErrHasQuarterly = errors.New("该公司提交 10-Q，季报已在 SEC 数据里")

// ErrNoValuation: the screen didn't fetch market data for the company (it failed L1).
var ErrNoValuation = errors.New("这家公司未通过 L1，筛选不拉取它的行情")

// ErrNoQuarterly: Yahoo has no usable four quarters for the company.
var ErrNoQuarterly = errors.New("无法从 Yahoo 得到最新 12 个月")

// RefreshQuarterly re-evaluates one foreign filer with its latest TTM summed from Yahoo
// quarterly figures, as the screen does for companies that pass L1. prev is the company's
// evaluation in the latest run; its peer hints (computed across all companies) carry over.
func RefreshQuarterly(ctx context.Context, cfg config.Config, prev *screen.Evaluation) (*screen.Evaluation, error) {
	return RefreshQuarterlyWith(ctx, cfg, nil, prev)
}

// RefreshQuarterlyWith is RefreshQuarterly using a shared Gateway.
func RefreshQuarterlyWith(ctx context.Context, cfg config.Config, gw *gateway.Gateway, prev *screen.Evaluation) (*screen.Evaluation, error) {
	return refreshQuarterly(ctx, cfg, ensureGateway(cfg, gw), prev, false)
}

// RebuildQuarterly uses the quarterly rows attached to the reviewed period, even offline.
func RebuildQuarterly(ctx context.Context, cfg config.Config, prev *screen.Evaluation) (*screen.Evaluation, error) {
	return RebuildQuarterlyWith(ctx, cfg, nil, prev)
}

// RebuildQuarterlyWith is RebuildQuarterly using a shared Gateway.
func RebuildQuarterlyWith(ctx context.Context, cfg config.Config, gw *gateway.Gateway, prev *screen.Evaluation) (*screen.Evaluation, error) {
	return refreshQuarterly(ctx, cfg, ensureGateway(cfg, gw), prev, true)
}

func ensureGateway(cfg config.Config, gw *gateway.Gateway) *gateway.Gateway {
	if gw != nil {
		return gw
	}
	return gateway.New(cfg)
}

func annualFallback(end, fiscalEnd string) string {
	return fmt.Sprintf("截至 %s 的滚动四季资本开支未能完整核验，采用 %s 年报估值。", end, fiscalEnd)
}

func refreshQuarterly(ctx context.Context, cfg config.Config, gw *gateway.Gateway, prev *screen.Evaluation, manual bool) (*screen.Evaluation, error) {
	c := prev.Company
	if len(c.TTM) > 0 && c.TTM[len(c.TTM)-1].Source != "yahoo" {
		return nil, ErrHasQuarterly
	}
	if len(c.Years) == 0 {
		return nil, ErrNoQuarterly
	}
	yc := gw.Yahoo
	carryQuarterFacts(&c, prev.Latest())
	c.TTM = nil
	var y *model.Year
	var err error
	if manual {
		q, loadErr := yc.CachedQuarterly(c.Ticker, quarterTypes)
		if loadErr != nil {
			return nil, fmt.Errorf("请更新季度明细再补录：%w", loadErr)
		}
		y, err = quarterlyPeriod(&c, q, prev.Latest().Overrides...)
		if err == nil && y.End != prev.Latest().End {
			return nil, fmt.Errorf("季度已变化，请更新快照后再补录")
		}
	} else {
		y, err = yahooTTM(ctx, yc, gw.SEC, &c, priceAge, prev.Latest().Overrides...)
	}
	if err != nil {
		return nil, fmt.Errorf("%w：%w", ErrNoQuarterly, err)
	}
	if y.End <= c.Years[len(c.Years)-1].End {
		return nil, ErrNoQuarterly
	}
	guardPeriod(y, prev.Latest())
	if y.DataIssue != "" {
		// Latest and prior TTM windows both lack verifiable CapEx: fall back to the
		// latest audited annual report instead of suspending valuation.
		c.TTM = nil
	} else {
		c.TTM = []model.Year{*y}
	}
	fx, err := loadFX(ctx, yc, []*model.Company{&c}, chartAge)
	if err != nil {
		return nil, err
	}
	m := market(ctx, gw, &c, fx, chartAge)
	supplementAnnual(ctx, gw.SEC, &c, m, manual)
	m.Daily, _ = yc.CachedDailyHistory(c.Ticker)
	e := screen.Evaluate(&c, m, cfg, time.Now())
	if y.DataIssue != "" {
		e.Notes = append(e.Notes, annualFallback(y.End, c.Latest().End))
	}
	for _, h := range prev.Hints {
		if strings.HasPrefix(h.Text, "同行(") || strings.HasPrefix(h.Text, "同行业(") {
			e.Hints = append(e.Hints, h)
		}
	}
	return e, nil
}

// priceAge: a manual price update refetches a chart older than this (Yahoo's quote is
// itself delayed, so refetching more often gains nothing).
const priceAge = time.Minute

// RefreshPrice re-evaluates one company on the latest price (and FX rate), keeping its
// financials from the latest run, so the valuation, upside and stage follow today's price.
// When Yahoo cannot supply a price, it falls back to Nasdaq's public quote endpoint
// combined with the cached monthly chart, market cap, profile and FX history.
func RefreshPrice(ctx context.Context, cfg config.Config, prev *screen.Evaluation) (*screen.Evaluation, string, error) {
	return RefreshPriceWith(ctx, cfg, nil, prev)
}

// RefreshPriceWith is RefreshPrice using a shared Gateway.
func RefreshPriceWith(ctx context.Context, cfg config.Config, gw *gateway.Gateway, prev *screen.Evaluation) (*screen.Evaluation, string, error) {
	if prev.Latest().Source == "yahoo" && prev.FilingHash == "" && prev.SnapshotID == "" {
		return nil, "", fmt.Errorf("请先更新最新数据以核验季度资本开支")
	}
	if prev.Valuation == nil {
		return nil, "", ErrNoValuation
	}
	return refreshMarket(ctx, cfg, ensureGateway(cfg, gw), prev, false)
}

func refreshMarket(ctx context.Context, cfg config.Config, gw *gateway.Gateway, prev *screen.Evaluation, updateFiling bool) (*screen.Evaluation, string, error) {
	c := prev.Company
	now := time.Now()
	yc := gw.YahooFast

	m := &screen.Market{}
	source := "yahoo"
	rateLimited := false

	ch, err := yc.MonthlyChartFresh(ctx, c.Ticker, priceAge)
	if err == nil && (ch == nil || ch.Price <= 0) {
		err = fmt.Errorf("Yahoo 未返回有效价格")
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		rateLimited = errors.Is(err, fetch.ErrRateLimited)
		source = "nasdaq"
		var note string
		m.Chart, note, err = nasdaqChart(ctx, gw, c.Ticker, priceAge, prev)
		if err != nil {
			return nil, "", fmt.Errorf("Yahoo 行情更新失败，Nasdaq 备用报价不可用：%w", err)
		}
		m.Errors = append(m.Errors, "Yahoo 行情更新失败，"+note)
	} else {
		m.Chart = ch
	}

	if c.Currency != "USD" {
		fxSym := c.Currency + "=X"
		var fxCh *yahoo.Chart
		if !rateLimited {
			if got, ferr := yc.MonthlyChartFresh(ctx, fxSym, priceAge); ferr == nil {
				fxCh = got
			} else if ctx.Err() != nil {
				return nil, "", ctx.Err()
			} else if errors.Is(ferr, fetch.ErrRateLimited) {
				rateLimited = true
			}
		}
		if fxCh == nil {
			fxCh, _ = yc.CachedMonthlyChart(fxSym)
		}
		if fxCh != nil {
			m.FX, m.FXSpot = fxCh.Bars, fxCh.Price
		}
	}

	var capErr error
	if !rateLimited {
		m.MarketCaps, capErr = yc.MarketCapHistory(ctx, c.Ticker)
		rateLimited = errors.Is(capErr, fetch.ErrRateLimited)
	}
	if rateLimited || capErr != nil {
		if cached, err := yc.CachedMarketCaps(c.Ticker); err == nil {
			m.MarketCaps = cached
			m.Errors = append(m.Errors, "Yahoo 市值未更新，沿用本地历史市值。")
		} else if v := prev.Valuation; v != nil {
			m.Errors = append(m.Errors, "Yahoo 市值未更新，沿用上次估值中可核实的历史数据。")
			m.MarketCaps.ByMonth = map[string]float64{}
			for _, p := range v.Series {
				if p.ReportedCapUSD > 0 && len(p.Date) >= 7 {
					m.MarketCaps.ByMonth[p.Date[:7]] = p.ReportedCapUSD
				}
			}
		} else {
			m.Errors = append(m.Errors, "Yahoo 市值未更新，本地没有可用的历史市值。")
		}
	}
	if source == "nasdaq" {
		checkCapAnchor(m)
	}
	if updateFiling {
		supplementAnnual(ctx, gw.SEC, &c, m, false)
	}
	if m.MarketCaps.Latest == nil && (rateLimited || capErr != nil) {
		if q := screen.CompanyQuote(&c, m, now); q == nil || !q.CapEstimated {
			m.MarketCaps.Latest = marketCapFromPrev(prev, m.Chart)
		}
	}

	if !rateLimited {
		if pr, perr := yc.Profile(ctx, c.Ticker); perr == nil {
			m.Profile = pr
		} else if errors.Is(perr, fetch.ErrRateLimited) {
			rateLimited = true
		} else {
			m.Errors = append(m.Errors, "行业: "+perr.Error())
		}
	}
	if m.Profile == nil || m.Profile.Industry == "" {
		if pr, cerr := yc.CachedProfile(c.Ticker); cerr == nil {
			m.Profile = pr
		} else if prev.Sector != "" || prev.Industry != "" {
			m.Profile = &yahoo.Profile{Sector: prev.Sector, Industry: prev.Industry, QuoteType: "EQUITY"}
		}
	}

	e := screen.Evaluate(&c, m, cfg, now)
	if e.Valuation == nil {
		return nil, "", fmt.Errorf("估值重算失败：%s", strings.Join(e.Notes, "；"))
	}
	for _, h := range prev.Hints {
		if strings.HasPrefix(h.Text, "同行(") || strings.HasPrefix(h.Text, "同行业(") {
			e.Hints = append(e.Hints, h)
		}
	}
	return e, source, nil
}

// RefreshCompany checks filings and quotes independently. A failed quote must not
// overwrite a usable valuation with a partially evaluated company.
func RefreshCompany(ctx context.Context, cfg config.Config, client *fetch.Client, prev *screen.Evaluation) (*screen.Evaluation, string, string, error) {
	gw := gateway.New(cfg)
	if client != nil {
		gw.SEC = client
	}
	return RefreshCompanyWith(ctx, cfg, gw, prev)
}

// RefreshCompanyWith is RefreshCompany using a shared Gateway.
func RefreshCompanyWith(ctx context.Context, cfg config.Config, gw *gateway.Gateway, prev *screen.Evaluation) (*screen.Evaluation, string, string, error) {
	gw = ensureGateway(cfg, gw)
	c, factsErr := sec.CompanyFacts(ctx, gw.SEC, &prev.Company)
	incompleteEnd := ""
	if factsErr == nil {
		hadQuarter := prev.Latest().Source == "yahoo" && c.Latest().End < prev.Latest().End
		checkForeign := c.Currency != "USD" && c.Latest().End < time.Now().AddDate(0, 0, -100).Format(time.DateOnly)
		if len(c.TTM) == 0 && (hadQuarter || checkForeign) {
			carryQuarterFacts(c, prev.Latest())
			y, err := yahooTTM(ctx, gw.Yahoo, gw.SEC, c, priceAge, prev.Latest().Overrides...)
			if err == nil {
				guardPeriod(y, prev.Latest())
				c.TTM = []model.Year{*y}
			} else if hadQuarter {
				factsErr = err
			}
		}
		if factsErr == nil {
			factsErr = checkPeriod(c, &prev.Company)
		}
	}
	warning := ""
	if factsErr != nil {
		if prev.Latest().Source == "yahoo" && prev.FilingHash == "" && prev.SnapshotID == "" {
			return nil, "", "", factsErr
		}
		warning = "财报未更新：" + factsErr.Error()
		fallback := prev.Company
		c = &fallback
		if prev.Latest().Source == "yahoo" && (prev.Latest().DataIssue != "" || prev.Latest().SBC == nil) {
			if q, err := gw.Yahoo.CachedQuarterly(c.Ticker, quarterTypes); err == nil {
				if y, err := filingPeriod(ctx, gw.SEC, c, q, prev.Latest().Overrides...); err == nil {
					if y.DataIssue != "" {
						incompleteEnd = y.End
						c.TTM = nil
					} else {
						c.TTM = []model.Year{*y}
					}
				}
			}
		}
	}
	if issue := c.Latest().DataIssue; issue != "" {
		if len(c.Years) > 0 && len(c.TTM) > 0 {
			// Fall back to the latest audited annual report when TTM has unresolved CapEx issues.
			incompleteEnd = c.Latest().End
			c.TTM = nil
		} else {
			e := screen.Evaluate(c, nil, cfg, time.Now())
			WithMarketContext(ctx, cfg, gw.Yahoo, e)
			return e, "", issue, nil
		}
	}
	input := *prev
	input.Company = *c
	if prev.Valuation == nil {
		e := screen.Evaluate(c, nil, cfg, time.Now())
		if e.Stage == 0 && prev.Latest().DataIssue == "" && prev.Quote == nil {
			if factsErr != nil {
				return nil, "", "", factsErr
			}
			return e, "", "", nil
		}
	}
	e, source, err := refreshMarket(ctx, cfg, gw, &input, true)
	if err != nil {
		return nil, "", "", fmt.Errorf("%s行情更新失败，本次结果未保存：%w", warning, err)
	}
	if incompleteEnd != "" {
		e.Notes = append(e.Notes, annualFallback(incompleteEnd, c.Latest().End))
	}
	return e, source, warning, nil
}

func guardPeriod(y *model.Year, prev model.Year) {
	for _, fact := range y.FilingCapex {
		if fact.End == y.End && fact.Capex != nil {
			return
		}
	}
	for _, o := range y.Overrides {
		if o.End == y.End && o.Capex != nil {
			return
		}
	}
	if y.End == prev.End && strings.Contains(prev.DataIssue, "完全相同") && (prev.Capex == nil || (y.Capex != nil && *y.Capex == *prev.Capex)) {
		y.DataIssue = prev.DataIssue
	}
	if y.End > prev.End && prev.TTM && prev.Capex != nil && y.Capex != nil && *y.Capex == *prev.Capex && prev.OCF != nil && y.OCF != nil && *y.OCF != *prev.OCF {
		y.DataIssue = "新报告期经营现金流变化，TTM 资本开支完全相同，暂停估值。请核对 SEC 6-K / 20-F。"
	}
}

func checkPeriod(c, prev *model.Company) error {
	if prev.Latest().DataIssue == "" && c.Latest().End < prev.Latest().End {
		return fmt.Errorf("数据源财报早于已保存的报告期 %s", prev.Latest().End)
	}
	if c.Years[len(c.Years)-1].End < prev.Years[len(prev.Years)-1].End {
		return fmt.Errorf("数据源财报早于已保存的报告期 %s", prev.Years[len(prev.Years)-1].End)
	}
	return nil
}

func carryQuarterFacts(c *model.Company, prev model.Year) {
	if len(prev.FilingCapex) == 0 {
		return
	}
	if c.QuarterFacts == nil {
		c.QuarterFacts = map[string]model.QuarterOverride{}
	}
	for _, f := range prev.FilingCapex {
		cur := c.QuarterFacts[f.End]
		cur.End = f.End
		if cur.Source == "" {
			cur.Source = f.Source
		}
		if cur.Capex == nil && f.Capex != nil {
			cur.Capex = f.Capex
		}
		if cur.SBC == nil && f.SBC != nil {
			cur.SBC = f.SBC
		}
		if cur.RestrictedCash == nil && f.RestrictedCash != nil {
			cur.RestrictedCash = f.RestrictedCash
		}
		c.QuarterFacts[f.End] = cur
	}
}

// Keep any local monthly history, even when the second source fails. A full run
// can disclose and use that cache; an explicit price refresh requires a dated quote.
func nasdaqChart(ctx context.Context, gw *gateway.Gateway, ticker string, maxAge time.Duration, prev *screen.Evaluation) (*yahoo.Chart, string, error) {
	ch, _ := gw.Yahoo.CachedMonthlyChart(ticker)
	history := "无可用月线历史。"
	if ch != nil && len(ch.Bars) > 0 {
		history = "沿用 Yahoo 缓存月线。"
	}
	if ch == nil || len(ch.Bars) < 24 {
		if saved := chartFromPrev(prev); saved != nil && (ch == nil || len(ch.Bars) < len(saved.Bars)) {
			ch, history = saved, "沿用上次筛选的月线。"
		}
	}
	q, err := gw.NasdaqQuote(ctx, ticker, maxAge)
	if err != nil {
		return ch, history, err
	}
	if q.Date == "" {
		return ch, history, fmt.Errorf("Nasdaq 报价缺少可核验的常规交易日期")
	}
	if ch == nil {
		ch = &yahoo.Chart{Currency: "USD"}
	}
	if q.Date < ch.PriceDate || (len(ch.Bars) > 0 && q.Date < ch.Bars[len(ch.Bars)-1].Date) {
		return ch, history, fmt.Errorf("Nasdaq 报价日期 %s 早于本地行情", q.Date)
	}
	applySpotPrice(ch, q.Price, q.Date)
	return ch, fmt.Sprintf("采用 Nasdaq 常规报价（%s）。%s", q.Date, history), nil
}

// Repricing an observed market cap needs a historical close from its month.
// A lone spot or a long gap in the cached series cannot supply that anchor.
func checkCapAnchor(m *screen.Market) {
	cap := m.MarketCaps.Latest
	if cap == nil {
		return
	}
	if ch := m.Chart; ch != nil && len(cap.AsOf) >= 7 && (ch.PriceDate == "" || cap.AsOf <= ch.PriceDate) {
		for _, b := range ch.Bars {
			if b.Close > 0 && b.Date <= cap.AsOf && strings.HasPrefix(b.Date, cap.AsOf[:7]) {
				return
			}
		}
	}
	m.MarketCaps.Latest = nil
	m.Errors = append(m.Errors, "市值观测日 "+cap.AsOf+" 缺少可比的同期股价，未用于推算当前市值。")
}

// Price and date come from the same trade, independent of the retrieval clock.
func applySpotPrice(ch *yahoo.Chart, price float64, date string) {
	ch.Price, ch.PriceDate = price, date
	curYM := date[:7]
	n := len(ch.Bars)
	if n > 0 && strings.HasPrefix(ch.Bars[n-1].Date, curYM) {
		ch.Bars[n-1].Date = date
		ch.Bars[n-1].Close = price
		// Yahoo's 1mo chart often carries both YYYY-MM-01 and the latest trading day in the
		// current month with identical prices; keep them aligned when both are in curYM.
		if n >= 2 && strings.HasPrefix(ch.Bars[n-2].Date, curYM) {
			ch.Bars[n-2].Close = price
		}
		return
	}
	ch.Bars = append(ch.Bars, yahoo.Bar{Date: date, Close: price})
}

func chartFromPrev(prev *screen.Evaluation) *yahoo.Chart {
	if prev == nil || prev.Valuation == nil || len(prev.Valuation.Series) == 0 {
		return nil
	}
	bars := make([]yahoo.Bar, 0, len(prev.Valuation.Series))
	for _, p := range prev.Valuation.Series {
		if p.Date != "" && p.Price > 0 {
			bars = append(bars, yahoo.Bar{Date: p.Date, Close: p.Price})
		}
	}
	if len(bars) == 0 {
		return nil
	}
	return &yahoo.Chart{Currency: "USD", Price: prev.Valuation.Price, Bars: bars}
}

func marketCapFromPrev(prev *screen.Evaluation, ch *yahoo.Chart) *yahoo.MarketCap {
	if prev == nil || prev.Valuation == nil || prev.Valuation.MarketCapEstimated || prev.Valuation.MarketCapUSD <= 0 || prev.Valuation.Price <= 0 {
		return nil
	}
	if ch == nil || len(ch.Bars) == 0 || ch.Bars[0].Close <= 0 {
		return nil
	}
	// Anchor against the oldest bar (never touched by applySpotPrice) so MarketCapUSD scales
	// strictly proportionally to newPrice / prev.Valuation.Price.
	ref := ch.Bars[0]
	return &yahoo.MarketCap{
		AsOf:  ref.Date,
		Value: prev.Valuation.MarketCapUSD * ref.Close / prev.Valuation.Price,
	}
}
