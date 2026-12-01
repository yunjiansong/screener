package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/fetch"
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
	c := prev.Company
	if len(c.TTM) > 0 && c.TTM[len(c.TTM)-1].Source != "yahoo" {
		return nil, ErrHasQuarterly
	}
	if len(c.Years) == 0 {
		return nil, ErrNoQuarterly
	}
	yc := yahooClient(cfg)
	c.TTM = nil
	y, err := yahooTTM(ctx, yc, &c, priceAge)
	if err != nil {
		return nil, fmt.Errorf("%w：%w", ErrNoQuarterly, err)
	}
	if y.End <= c.Years[len(c.Years)-1].End {
		return nil, ErrNoQuarterly
	}
	c.TTM = []model.Year{*y}
	fx, err := loadFX(ctx, yc, []*model.Company{&c}, chartAge)
	if err != nil {
		return nil, err
	}
	e := screen.Evaluate(&c, market(ctx, yc, &c, fx, chartAge), cfg, time.Now())
	for _, h := range prev.Hints {
		if strings.HasPrefix(h.Text, "同行(") || strings.HasPrefix(h.Text, "同行业(") {
			e.Hints = append(e.Hints, h)
		}
	}
	return e, nil
}

func yahooClient(cfg config.Config) *yahoo.Client {
	return yahoo.New(fetch.New("Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36", filepath.Join(cfg.DataDir, "cache"), 2))
}

// priceAge: a manual price update refetches a chart older than this (Yahoo's quote is
// itself delayed, so refetching more often gains nothing).
const priceAge = time.Minute

// Overridable in tests.
var nasdaqBaseURL = "https://api.nasdaq.com"

// RefreshPrice re-evaluates one company on the latest price (and FX rate), keeping its
// financials from the latest run, so the valuation, upside and stage follow today's price.
// When Yahoo returns 429 Too Many Requests, it falls back to Nasdaq's public quote endpoint
// combined with the cached monthly chart, market cap, profile and FX history.
func RefreshPrice(ctx context.Context, cfg config.Config, prev *screen.Evaluation) (*screen.Evaluation, string, error) {
	if prev.Valuation == nil {
		return nil, "", ErrNoValuation
	}
	return refreshMarket(ctx, cfg, prev)
}

func refreshMarket(ctx context.Context, cfg config.Config, prev *screen.Evaluation) (*screen.Evaluation, string, error) {
	c := prev.Company
	now := time.Now()
	yc := yahoo.New(fetch.New("Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36", filepath.Join(cfg.DataDir, "cache"), 2).MaxAttempts(2))

	m := &screen.Market{}
	source := "yahoo"
	rateLimited := false

	ch, err := yc.MonthlyChartFresh(ctx, c.Ticker, priceAge)
	if err != nil {
		if !errors.Is(err, fetch.ErrRateLimited) {
			return nil, "", fmt.Errorf("Yahoo 没有返回行情：%w", err)
		}
		rateLimited = true
		source = "nasdaq"
		price, nerr := nasdaqPrice(ctx, cfg, c.Ticker)
		if nerr != nil {
			return nil, "", fmt.Errorf("Yahoo 限流（429），Nasdaq 备用报价也失败：%w", nerr)
		}
		cached, cerr := yc.CachedMonthlyChart(c.Ticker)
		if cerr != nil || len(cached.Bars) < 24 {
			cached = chartFromPrev(prev)
		}
		if cached == nil || len(cached.Bars) < 24 {
			return nil, "", fmt.Errorf("Yahoo 限流（429），且本地缺少 %s 的月线缓存，无法重算估值", c.Ticker)
		}
		applySpotPrice(cached, price, now)
		m.Chart = cached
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

	if !rateLimited {
		if mc, merr := yc.MarketCapHistory(ctx, c.Ticker); merr == nil {
			m.MarketCaps = mc
		} else if errors.Is(merr, fetch.ErrRateLimited) {
			rateLimited = true
		} else {
			m.Errors = append(m.Errors, "市值: "+merr.Error())
		}
	}
	if rateLimited {
		if cached, err := yc.CachedMarketCaps(c.Ticker); err == nil {
			m.MarketCaps = cached
		} else if v := prev.Valuation; v != nil {
			m.MarketCaps.ByMonth = map[string]float64{}
			for _, p := range v.Series {
				if p.ReportedCapUSD > 0 && len(p.Date) >= 7 {
					m.MarketCaps.ByMonth[p.Date[:7]] = p.ReportedCapUSD
				}
			}
		}
		if m.MarketCaps.Latest == nil {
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
	if m.Profile == nil && rateLimited {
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
	c, factsErr := sec.CompanyFacts(ctx, client, &prev.Company)
	if factsErr == nil {
		if prev.Latest().Source == "yahoo" && len(c.TTM) == 0 && c.Latest().End < prev.Latest().End {
			var y *model.Year
			y, factsErr = yahooTTM(ctx, yahooClient(cfg), c, priceAge)
			if factsErr == nil {
				c.TTM = []model.Year{*y}
			}
		}
		if factsErr == nil {
			factsErr = checkPeriod(c, &prev.Company)
		}
	}
	warning := ""
	if factsErr != nil {
		warning = "财报未更新：" + factsErr.Error()
		c = &prev.Company
	}
	input := *prev
	input.Company = *c
	if prev.Valuation == nil {
		e := screen.Evaluate(c, nil, cfg, time.Now())
		if e.Stage == 0 {
			if factsErr != nil {
				return nil, "", "", factsErr
			}
			return e, "", "", nil
		}
	}
	e, source, err := refreshMarket(ctx, cfg, &input)
	if err != nil {
		return nil, "", "", fmt.Errorf("%s行情更新失败，本次结果未保存：%w", warning, err)
	}
	return e, source, warning, nil
}

func checkPeriod(c, prev *model.Company) error {
	if c.Latest().End < prev.Latest().End || c.Years[len(c.Years)-1].End < prev.Years[len(prev.Years)-1].End {
		return fmt.Errorf("数据源财报早于已保存的报告期 %s", prev.Latest().End)
	}
	return nil
}

// nasdaqPrice fetches the latest US-listed stock price from Nasdaq's public quote API.
func nasdaqPrice(ctx context.Context, cfg config.Config, ticker string) (float64, error) {
	sym := nasdaqSymbol(ticker)
	u := fmt.Sprintf("%s/api/quote/%s/info?assetclass=stocks", nasdaqBaseURL, url.PathEscape(sym))
	web := fetch.New("Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36",
		filepath.Join(cfg.DataDir, "cache"), 2).MaxAttempts(2)
	hdr := http.Header{}
	hdr.Set("Accept", "application/json")
	hdr.Set("Origin", "https://www.nasdaq.com")
	hdr.Set("Referer", "https://www.nasdaq.com/")
	body, err := web.GetWith(ctx, u, "nasdaq/quote/"+sym+".json", priceAge, hdr)
	if err != nil {
		return 0, err
	}
	var resp struct {
		Data *struct {
			PrimaryData *struct {
				LastSalePrice string `json:"lastSalePrice"`
			} `json:"primaryData"`
			SecondaryData *struct {
				LastSalePrice string `json:"lastSalePrice"`
			} `json:"secondaryData"`
		} `json:"data"`
		Status struct {
			RCode int `json:"rCode"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, fmt.Errorf("解析 Nasdaq 报价失败: %w", err)
	}
	if resp.Data == nil {
		return 0, fmt.Errorf("Nasdaq 无 %s 报价（rCode=%d）", sym, resp.Status.RCode)
	}
	if resp.Data.PrimaryData != nil {
		if p, err := parseUSDPrice(resp.Data.PrimaryData.LastSalePrice); err == nil {
			return p, nil
		}
	}
	if resp.Data.SecondaryData != nil {
		if p, err := parseUSDPrice(resp.Data.SecondaryData.LastSalePrice); err == nil {
			return p, nil
		}
	}
	return 0, fmt.Errorf("Nasdaq 返回的 %s 现价无效", sym)
}

func nasdaqSymbol(ticker string) string {
	return strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(ticker)), "-", ".")
}

func parseUSDPrice(s string) (float64, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "$")
	s = strings.ReplaceAll(s, ",", "")
	if s == "" || strings.EqualFold(s, "N/A") {
		return 0, fmt.Errorf("empty price")
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("invalid price %q", s)
	}
	return v, nil
}

// applySpotPrice updates the chart's spot price and its current-month bar(s) so valuation,
// 5y high and drawdown reflect the fresh quote while keeping historical months intact.
func applySpotPrice(ch *yahoo.Chart, price float64, now time.Time) {
	ch.Price = price
	today := now.UTC().Format(time.DateOnly)
	curYM := today[:7]
	n := len(ch.Bars)
	if n > 0 && strings.HasPrefix(ch.Bars[n-1].Date, curYM) {
		ch.Bars[n-1].Date = today
		ch.Bars[n-1].Close = price
		// Yahoo's 1mo chart often carries both YYYY-MM-01 and the latest trading day in the
		// current month with identical prices; keep them aligned when both are in curYM.
		if n >= 2 && strings.HasPrefix(ch.Bars[n-2].Date, curYM) {
			ch.Bars[n-2].Close = price
		}
		return
	}
	ch.Bars = append(ch.Bars, yahoo.Bar{Date: today, Close: price})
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
