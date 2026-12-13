// Package pipeline runs one full screen: universe → SEC fundamentals → layer 1 → Yahoo market
// data for survivors → layers 2-3 → peer hints → persisted run.
package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/fetch"
	"stockscreener/internal/gateway"
	"stockscreener/internal/model"
	"stockscreener/internal/screen"
	"stockscreener/internal/sec"
	"stockscreener/internal/store"
	"stockscreener/internal/yahoo"
)

type Funnel struct {
	Universe         int     `json:"universe"`         // operating companies listed on the chosen exchanges
	WithFundamentals int     `json:"withFundamentals"` // annual cash-flow data found in SEC XBRL
	Quality          int     `json:"quality"`          // passed layer 1
	Dislocation      int     `json:"dislocation"`      // passed layers 1-2
	Convexity        int     `json:"convexity"`        // passed layers 1-3
	MarketFetched    int     `json:"marketFetched"`
	Seconds          float64 `json:"seconds"`
}

// Run executes the screen using a fresh Gateway; prefer RunWith inside long-lived servers.
func Run(ctx context.Context, cfg config.Config, st *store.Store, report func(string)) (*Funnel, error) {
	effective, _, err := st.ScreenConfig(cfg)
	if err != nil {
		return nil, err
	}
	return RunWith(ctx, effective, st, gateway.New(effective), report)
}

// RunWith executes the screen with a shared Gateway and stores the results; report receives progress.
func RunWith(ctx context.Context, cfg config.Config, st *store.Store, gw *gateway.Gateway, report func(string)) (*Funnel, error) {
	if gw == nil {
		gw = gateway.New(cfg)
	}
	started := time.Now()
	runID, err := st.StartRun(cfg)
	if err != nil {
		return nil, err
	}
	say := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		st.SetMessage(runID, msg)
		if report != nil {
			report(msg)
		}
	}
	extra, err := st.QuarterlyCIKs()
	if err != nil {
		return nil, err
	}
	prior, err := st.YahooTTMFacts()
	if err != nil {
		_ = st.FinishRun(runID, err, nil)
		return nil, err
	}
	if len(prior) == 0 {
		if previous, perr := st.LatestDoneRun(); perr == nil && previous != nil {
			err = st.EachDetail(previous.ID, 0, func(raw []byte) {
				var e struct {
					CIK int
					TTM []model.Year
				}
				if json.Unmarshal(raw, &e) == nil && len(e.TTM) > 0 {
					y := e.TTM[len(e.TTM)-1]
					if y.Source == "yahoo" {
						prior[e.CIK] = y
					}
				}
			})
		}
		if err != nil {
			_ = st.FinishRun(runID, err, nil)
			return nil, err
		}
	}
	ledger, err := st.SixKOverrides()
	if err != nil {
		_ = st.FinishRun(runID, err, nil)
		return nil, err
	}
	funnel, evals, err := run(ctx, cfg, gw, extra, prior, say, ledger)
	if err == nil {
		funnel.Seconds = time.Since(started).Seconds()
		say("保存 %d 条结果", len(evals))
		err = st.SaveEvaluations(runID, evals)
	}
	if ferr := st.FinishRun(runID, err, funnel); err == nil {
		err = ferr
	}
	return funnel, err
}

// extra: companies to fetch market data (and Yahoo quarterly figures) for even when they
// fail L1 – the ones someone pulled the latest quarters for on the detail page.
func run(ctx context.Context, cfg config.Config, gw *gateway.Gateway, extra map[int]bool, prior map[int]model.Year, say func(string, ...any), ledger map[string][]model.QuarterOverride) (*Funnel, []*screen.Evaluation, error) {
	secClient := gw.SEC
	yc := gw.Yahoo
	f := &Funnel{}

	say("读取 SEC 上市公司列表")
	listings, err := sec.Listings(ctx, secClient, cfg.Exchanges)
	if err != nil {
		return f, nil, fmt.Errorf("SEC 公司列表: %w", err)
	}
	f.Universe = len(listings)

	zipPath := cfg.FactsZip
	if zipPath == "" {
		say("下载 SEC 全量财务数据包（约 1.4GB，%d 小时内只下载一次）", cfg.FactsMaxAgeH)
		if zipPath, err = sec.DownloadFacts(ctx, secClient, time.Duration(cfg.FactsMaxAgeH)*time.Hour); err != nil {
			return f, nil, fmt.Errorf("SEC 财务数据包: %w", err)
		}
	}

	say("解析 %d 家公司的年度财报", len(listings))
	companies, err := sec.ParseFacts(zipPath, listings, 12)
	if err != nil {
		return f, nil, err
	}

	now := time.Now()
	var evals []*screen.Evaluation
	var selected []*model.Company
	for _, c := range companies {
		if len(c.Years) == 0 {
			continue
		}
		e := screen.Evaluate(c, nil, cfg, now)
		evals = append(evals, e)
		if _, hadQuarter := prior[c.CIK]; hadQuarter || len(ledger[c.Ticker]) > 0 || e.Stage >= 1 || slices.Contains(cfg.AlwaysInclude, c.Ticker) || extra[c.CIK] {
			selected = append(selected, c)
		}
	}
	f.WithFundamentals = len(evals)

	fx, err := loadFXWithReference(ctx, yc, selected, chartAge, gw.ECBReferenceRates)
	if err != nil {
		return f, nil, err
	}

	say("获取 %d 家公司的行情与市值", len(selected))
	byCIK := map[int]*screen.Evaluation{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	jobs := make(chan *model.Company)
	done := 0
	for range 6 {
		wg.Go(func() {
			for c := range jobs {
				var incompleteEnd string
				// Foreign filers: latest TTM from Yahoo quarterly figures when SEC has only annual data.
				if len(c.TTM) == 0 && c.Years[len(c.Years)-1].End < now.AddDate(0, 0, -100).Format(time.DateOnly) {
					if y, err := yahooTTM(ctx, yc, secClient, c, 3*24*time.Hour, append(slices.Clone(prior[c.CIK].Overrides), ledger[c.Ticker]...)...); err == nil {
						if old, ok := prior[c.CIK]; ok {
							guardPeriod(y, old)
						}
						if y.DataIssue == "" {
							c.TTM = []model.Year{*y}
						} else {
							incompleteEnd = y.End
						}
					} else if old, ok := prior[c.CIK]; ok && old.End > c.Latest().End && old.DataIssue == "" {
						c.TTM = []model.Year{old}
					}
				}
				m := market(ctx, gw, c, fx, chartAge)
				if incompleteEnd != "" {
					m.Errors = append(m.Errors, annualFallback(incompleteEnd, c.Latest().End))
				}
				supplementAnnual(ctx, secClient, c, m, false)
				e := screen.Evaluate(c, m, cfg, now)
				mu.Lock()
				byCIK[c.CIK] = e
				done++
				if done%50 == 0 {
					say("行情进度 %d/%d", done, len(selected))
				}
				mu.Unlock()
			}
		})
	}
	for _, c := range selected {
		jobs <- c
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return f, nil, err
	}
	f.MarketFetched = len(byCIK)

	var withMarket []*screen.Evaluation
	for i, e := range evals {
		if m, ok := byCIK[e.CIK]; ok {
			evals[i] = m
			withMarket = append(withMarket, m)
		}
	}
	screen.AddPeerHints(withMarket)
	for _, e := range evals {
		if e.Stage >= 1 {
			f.Quality++
		}
		if e.Stage >= 2 {
			f.Dislocation++
		}
		if e.Stage >= 3 {
			f.Convexity++
		}
	}
	return f, evals, nil
}

// chartAge is how old a cached monthly chart may be during a screen.
const chartAge = 20 * time.Hour

func market(ctx context.Context, gw *gateway.Gateway, c *model.Company, fx map[string]*fxRate, maxAge time.Duration) *screen.Market {
	yc := gw.Yahoo
	m := &screen.Market{}
	if rate := fx[c.Currency]; rate != nil {
		m.FX, m.FXSpot = rate.Bars, rate.Price
		if rate.note != "" {
			m.Errors = append(m.Errors, rate.note)
		}
	}
	ch, err := yc.MonthlyChartFresh(ctx, c.Ticker, maxAge)
	if err == nil && (ch == nil || ch.Price <= 0) {
		err = fmt.Errorf("Yahoo 未返回有效价格")
	}
	m.Chart = ch
	limited := errors.Is(err, fetch.ErrRateLimited)
	fallback := err != nil && ctx.Err() == nil
	if fallback {
		var note string
		m.Chart, note, err = nasdaqChart(ctx, gw, c.Ticker, maxAge, nil)
		if err != nil {
			m.Errors = append(m.Errors, "Yahoo 行情更新失败，Nasdaq 备用报价不可用："+err.Error()+"。"+note)
		} else {
			m.Errors = append(m.Errors, "Yahoo 行情更新失败，"+note)
		}
	}
	if !limited {
		m.MarketCaps, err = yc.MarketCapHistory(ctx, c.Ticker)
		limited = errors.Is(err, fetch.ErrRateLimited)
	}
	if limited || err != nil {
		if m.MarketCaps, err = yc.CachedMarketCaps(c.Ticker); err == nil {
			m.Errors = append(m.Errors, "Yahoo 市值未更新，沿用本地历史市值。")
		} else {
			m.Errors = append(m.Errors, "Yahoo 市值未更新，本地没有可用的历史市值。")
		}
	}
	if fallback {
		checkCapAnchor(m)
	}
	if !limited {
		m.Profile, err = yc.Profile(ctx, c.Ticker)
	}
	if limited || err != nil {
		if m.Profile, err = yc.CachedProfile(c.Ticker); err == nil {
			m.Errors = append(m.Errors, "Yahoo 行业资料未更新，沿用本地缓存。")
		} else {
			m.Errors = append(m.Errors, "Yahoo 行业资料未更新，本地没有可用的行业缓存。")
		}
	}
	return m
}

type fxRate struct {
	yahoo.Chart
	note string
}

func loadFX(ctx context.Context, yc *yahoo.Client, companies []*model.Company, maxAge time.Duration) (map[string]*fxRate, error) {
	return loadFXWithReference(ctx, yc, companies, maxAge, nil)
}

// A full run can use one dated ECB table for missing spot quotes. Fiscal-period
// conversions still use only the original monthly Yahoo observations.
func loadFXWithReference(ctx context.Context, yc *yahoo.Client, companies []*model.Company, maxAge time.Duration,
	reference func(context.Context) (*gateway.ECBRates, error)) (map[string]*fxRate, error) {
	out := map[string]*fxRate{}
	fullRun := reference != nil
	var ecb *gateway.ECBRates
	for _, c := range companies {
		if c.Currency == "USD" || out[c.Currency] != nil {
			continue
		}
		symbol := c.Currency + "=X"
		ch, err := yc.MonthlyChartFresh(ctx, symbol, maxAge)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			ch, _ = yc.CachedMonthlyChart(symbol)
		}
		rate := &fxRate{}
		out[c.Currency] = rate
		if ch != nil {
			rate.Chart = *ch
		}
		if !fullRun || (err == nil && rate.Price > 0 && rate.PriceDate != "") {
			continue
		}
		if reference != nil {
			ecb, _ = reference(ctx)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			reference = nil // one table per run, including unsuccessful requests
		}
		if ecb != nil && ecb.PerUSD[c.Currency] > 0 && (rate.Price <= 0 || (rate.PriceDate != "" && ecb.Date > rate.PriceDate)) {
			rate.Price, rate.PriceDate = ecb.PerUSD[c.Currency], ecb.Date
			rate.note = fmt.Sprintf("%s 即期汇率采用 ECB %s 参考价。", c.Currency, ecb.Date)
		} else if rate.Price > 0 {
			date := rate.PriceDate
			if date == "" {
				date = "交易日未知"
			}
			rate.note = fmt.Sprintf("%s 即期汇率未更新，沿用 Yahoo 缓存（%s）。", c.Currency, date)
		} else {
			rate.note = c.Currency + " 缺少可用的即期汇率。"
		}
	}
	return out, nil
}
