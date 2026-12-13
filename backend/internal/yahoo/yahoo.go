// Package yahoo reads prices, market cap, sector and FX from Yahoo Finance's public JSON endpoints.
// These endpoints are unofficial: no SLA, and they may change or rate-limit without notice.
package yahoo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"stockscreener/internal/fetch"
)

type Bar struct {
	Date   string  `json:"date"` // month start, YYYY-MM-DD
	Close  float64 `json:"close"`
	Volume float64 `json:"volume,omitempty"` // shares traded (daily charts)
}

type Chart struct {
	Currency  string
	Price     float64
	PriceDate string // exchange-local date of the regularMarketPrice, when supplied
	Bars      []Bar  // monthly, split-adjusted, ascending
}

type Profile struct {
	Sector, Industry, QuoteType string
}

type MarketCap struct {
	AsOf  string
	Value float64
}

// MarketCaps keeps the spot valuation anchor separate from month-end observations.
type MarketCaps struct {
	Latest  *MarketCap
	ByMonth map[string]float64 // USD, YYYY-MM; only calendar month-end observations
}

type reportedPoint struct {
	AsOfDate      string `json:"asOfDate"`
	CurrencyCode  string `json:"currencyCode"`
	ReportedValue struct {
		Raw *float64 `json:"raw"`
	} `json:"reportedValue"`
}

type Client struct{ c *fetch.Client }

func New(c *fetch.Client) *Client { return &Client{c} }

// MonthlyChart returns ~10 years of monthly closes. symbol is a Yahoo symbol, e.g. "PDD" or "CNY=X".
func (y *Client) MonthlyChart(ctx context.Context, symbol string) (*Chart, error) {
	return y.MonthlyChartFresh(ctx, symbol, 20*time.Hour)
}

// MonthlyChartFresh is MonthlyChart with a caller-chosen cache age (a manual price update).
func (y *Client) MonthlyChartFresh(ctx context.Context, symbol string, maxAge time.Duration) (*Chart, error) {
	return y.chart(ctx, symbol, "10y", "1mo", "yahoo/chart/"+symbol+".json", maxAge)
}

// DailyChart returns ~6 months of daily closes, dated in New York time; used to measure
// the price reaction to news.
func (y *Client) DailyChart(ctx context.Context, symbol string) (*Chart, error) {
	return y.DailyChartFresh(ctx, symbol, 6*time.Hour)
}

// DailyChartFresh is DailyChart with a caller-chosen cache age (alerts want fresh prices).
func (y *Client) DailyChartFresh(ctx context.Context, symbol string, maxAge time.Duration) (*Chart, error) {
	return y.chart(ctx, symbol, "6mo", "1d", "yahoo/daily/"+symbol+".json", maxAge)
}

// DailyHistory returns ~2 years of daily closes (≈500 sessions), enough for a 200-day or
// 40-week moving average plus a year of chart. Fetched only on demand (company detail), with
// its own cache file so the short 6-month DailyChart used by alerts stays small.
func (y *Client) DailyHistory(ctx context.Context, symbol string) (*Chart, error) {
	return y.chart(ctx, symbol, "2y", "1d", "yahoo/daily2y/"+symbol+".json", 6*time.Hour)
}

var (
	newYork, _ = time.LoadLocation("America/New_York")
	// Overridable in tests.
	Query1Base = "https://query1.finance.yahoo.com"
	Query2Base = "https://query2.finance.yahoo.com"
)

func (y *Client) chart(ctx context.Context, symbol, rng, interval, key string, maxAge time.Duration) (*Chart, error) {
	u := fmt.Sprintf("%s/v8/finance/chart/%s?range=%s&interval=%s", Query1Base, url.PathEscape(symbol), rng, interval)
	body, err := y.c.Get(ctx, u, key, maxAge)
	if err != nil {
		return nil, err
	}
	return parseChart(body, symbol, interval)
}

func (y *Client) CachedDailyHistory(symbol string) (*Chart, error) {
	body, err := y.c.GetCached("yahoo/daily2y/" + symbol + ".json")
	if err != nil {
		return nil, err
	}
	return parseChart(body, symbol, "1d")
}
func (y *Client) CachedDailyChart(symbol string) (*Chart, error) {
	body, err := y.c.GetCached("yahoo/daily/" + symbol + ".json")
	if err != nil {
		return nil, err
	}
	return parseChart(body, symbol, "1d")
}

// CachedMonthlyChart reads the previously cached monthly chart regardless of age.
func (y *Client) CachedMonthlyChart(symbol string) (*Chart, error) {
	body, err := y.c.GetCached("yahoo/chart/" + symbol + ".json")
	if err != nil {
		return nil, err
	}
	return parseChart(body, symbol, "1mo")
}

func parseChart(body []byte, symbol, interval string) (*Chart, error) {
	var r struct {
		Chart struct {
			Result []struct {
				Meta struct {
					Currency           string  `json:"currency"`
					RegularMarketPrice float64 `json:"regularMarketPrice"`
					RegularMarketTime  int64   `json:"regularMarketTime"`
					ExchangeTimezone   string  `json:"exchangeTimezoneName"`
					GMTOffset          *int    `json:"gmtoffset"`
				} `json:"meta"`
				Timestamp  []int64 `json:"timestamp"`
				Indicators struct {
					Quote []struct {
						Close  []*float64 `json:"close"`
						Volume []*float64 `json:"volume"`
					} `json:"quote"`
				} `json:"indicators"`
			} `json:"result"`
		} `json:"chart"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("chart %s: %w", symbol, err)
	}
	if len(r.Chart.Result) == 0 || len(r.Chart.Result[0].Indicators.Quote) == 0 {
		return nil, fmt.Errorf("chart %s: empty", symbol)
	}
	res := r.Chart.Result[0]
	closes, volumes := res.Indicators.Quote[0].Close, res.Indicators.Quote[0].Volume
	out := &Chart{Currency: res.Meta.Currency, Price: res.Meta.RegularMarketPrice}
	if out.Price > 0 && res.Meta.RegularMarketTime > 0 {
		var loc *time.Location
		if zone := res.Meta.ExchangeTimezone; zone != "" && zone != "Local" {
			loc, _ = time.LoadLocation(zone)
		}
		if offset := res.Meta.GMTOffset; loc == nil && offset != nil && *offset >= -14*3600 && *offset <= 14*3600 {
			loc = time.FixedZone("", *offset)
		}
		if loc != nil {
			out.PriceDate = time.Unix(res.Meta.RegularMarketTime, 0).In(loc).Format(time.DateOnly)
		}
	}
	for i, ts := range res.Timestamp {
		if i < len(closes) && closes[i] != nil && *closes[i] > 0 {
			t := time.Unix(ts, 0).UTC()
			if interval == "1d" && newYork != nil {
				t = t.In(newYork)
			}
			b := Bar{Date: t.Format(time.DateOnly), Close: *closes[i]}
			if i < len(volumes) && volumes[i] != nil {
				b.Volume = *volumes[i]
			}
			out.Bars = append(out.Bars, b)
		}
	}
	if out.Price <= 0 && len(out.Bars) > 0 {
		out.Price = out.Bars[len(out.Bars)-1].Close
	}
	return out, nil
}

// MarketCapHistory requests the price chart's horizon in one call. Yahoo can return
// much less history. Existing quarterly-only cache entries remain usable until expiry.
func (y *Client) MarketCapHistory(ctx context.Context, symbol string) (MarketCaps, error) {
	now := time.Now().UTC()
	u := fmt.Sprintf("%s/ws/fundamentals-timeseries/v1/finance/timeseries/%s?type=monthlyMarketCap,quarterlyMarketCap,annualMarketCap&period1=%d&period2=%d",
		Query1Base, url.PathEscape(symbol), now.AddDate(-10, 0, 0).Unix(), now.Unix())
	body, err := y.c.GetValidated(ctx, u, "yahoo/mcap/"+symbol+".json", 7*24*time.Hour, func(raw []byte) error {
		caps, err := parseMarketCaps(raw, symbol, now)
		if err != nil {
			return err
		}
		// A partial response may contain old history but lose the only usable
		// spot anchor. Let the caller label the fallback without resetting its age.
		if caps.Latest == nil {
			if previous, err := y.CachedMarketCaps(symbol); err == nil && previous.Latest != nil {
				return fmt.Errorf("market cap %s: history only, missing recent USD observations", symbol)
			}
		}
		return nil
	})
	if err != nil {
		return MarketCaps{}, err
	}
	return parseMarketCaps(body, symbol, now)
}

func (y *Client) CachedMarketCaps(symbol string) (MarketCaps, error) {
	body, err := y.c.GetCached("yahoo/mcap/" + symbol + ".json")
	if err != nil {
		return MarketCaps{}, err
	}
	return parseMarketCaps(body, symbol, time.Now().UTC())
}

func parseMarketCaps(body []byte, symbol string, now time.Time) (MarketCaps, error) {
	var r struct {
		Timeseries struct {
			Result []map[string]json.RawMessage `json:"result"`
			Error  *struct{ Code string }       `json:"error"`
		} `json:"timeseries"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return MarketCaps{}, fmt.Errorf("market cap %s: %w", symbol, err)
	}
	if r.Timeseries.Error != nil {
		return MarketCaps{}, fmt.Errorf("market cap %s: Yahoo error %s", symbol, r.Timeseries.Error.Code)
	}
	byDate := map[string]float64{}
	quarters := map[string]bool{}
	for _, row := range r.Timeseries.Result {
		// Older cache entries can omit the symbol.
		if raw := row["meta"]; raw != nil {
			var meta struct{ Symbol []string }
			if err := json.Unmarshal(raw, &meta); err != nil {
				return MarketCaps{}, fmt.Errorf("market cap %s: %w", symbol, err)
			}
			if len(meta.Symbol) > 1 || len(meta.Symbol) == 1 && !strings.EqualFold(meta.Symbol[0], symbol) {
				return MarketCaps{}, fmt.Errorf("market cap %s: unexpected symbol %q", symbol, meta.Symbol)
			}
		}
		for _, key := range []string{"monthlyMarketCap", "quarterlyMarketCap", "annualMarketCap"} {
			var values []reportedPoint
			if raw := row[key]; raw == nil || json.Unmarshal(raw, &values) != nil {
				continue
			}
			for _, v := range values {
				end, err := time.Parse(time.DateOnly, v.AsOfDate)
				if err != nil || end.After(now) ||
					v.CurrencyCode != "USD" || v.ReportedValue.Raw == nil || *v.ReportedValue.Raw <= 0 {
					continue
				}
				value := *v.ReportedValue.Raw
				if prev, ok := byDate[v.AsOfDate]; ok && prev != value {
					value = 0 // conflicting reports: omit this month regardless of response order
				}
				byDate[v.AsOfDate] = value
				if key == "quarterlyMarketCap" {
					quarters[v.AsOfDate] = true
				}
			}
		}
	}
	caps := MarketCaps{ByMonth: map[string]float64{}}
	spotFrom := now.AddDate(-2, 0, 0).Format(time.DateOnly) // previous spot request window
	var latest, latestQuarter string
	for end, value := range byDate {
		if value == 0 {
			continue
		}
		date, _ := time.Parse(time.DateOnly, end)
		monthEnd := date.AddDate(0, 0, 1).Day() == 1
		if monthEnd {
			caps.ByMonth[end[:7]] = value
		}
		if end >= spotFrom && (quarters[end] || monthEnd) {
			latest = max(latest, end)
			if quarters[end] {
				latestQuarter = max(latestQuarter, end)
			}
		}
	}
	if len(caps.ByMonth) == 0 && latest == "" {
		return caps, fmt.Errorf("market cap %s: no usable USD observations", symbol)
	}
	// Preserve the old quarter-based spot valuation whenever that observation exists.
	if latestQuarter != "" {
		latest = latestQuarter
	}
	if latest != "" {
		caps.Latest = &MarketCap{latest, byDate[latest]}
	}
	return caps, nil
}

func (y *Client) Profile(ctx context.Context, symbol string) (*Profile, error) {
	u := Query2Base + "/v1/finance/search?quotesCount=3&newsCount=0&q=" + url.QueryEscape(symbol)
	body, err := y.c.Get(ctx, u, "yahoo/profile/"+symbol+".json", 30*24*time.Hour)
	if err != nil {
		return nil, err
	}
	return parseProfile(body, symbol)
}

// CachedProfile reads the previously cached company profile regardless of age.
func (y *Client) CachedProfile(symbol string) (*Profile, error) {
	body, err := y.c.GetCached("yahoo/profile/" + symbol + ".json")
	if err != nil {
		return nil, err
	}
	return parseProfile(body, symbol)
}

func parseProfile(body []byte, symbol string) (*Profile, error) {
	type quote struct {
		Symbol    string `json:"symbol"`
		Sector    string `json:"sectorDisp"`
		Industry  string `json:"industryDisp"`
		QuoteType string `json:"quoteType"`
	}
	var r struct {
		Quotes []quote `json:"quotes"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("profile %s: %w", symbol, err)
	}
	i := slices.IndexFunc(r.Quotes, func(q quote) bool { return q.Symbol == symbol })
	if i < 0 {
		return &Profile{}, nil
	}
	q := r.Quotes[i]
	return &Profile{q.Sector, q.Industry, q.QuoteType}, nil
}

// QuarterPoint is one quarterly value as Yahoo reports it.
type QuarterPoint struct {
	End      string
	Currency string
	Value    float64
}

// Quarterly fetches quarterly fundamentals (Yahoo keeps about the last five quarters).
// Keys are Yahoo types without the "quarterly" prefix, e.g. "TotalRevenue".
func (y *Client) Quarterly(ctx context.Context, symbol string, types []string, maxAge time.Duration) (map[string][]QuarterPoint, error) {
	now := time.Now()
	q := make([]string, len(types))
	for i, t := range types {
		q[i] = "quarterly" + t
	}
	u := fmt.Sprintf("%s/ws/fundamentals-timeseries/v1/finance/timeseries/%s?type=%s&period1=%d&period2=%d",
		Query1Base, url.PathEscape(symbol), strings.Join(q, ","), now.AddDate(-4, 0, 0).Unix(), now.Unix())
	body, err := y.c.GetValidated(ctx, u, "yahoo/quarterly-v2/"+symbol+".json", maxAge, func(raw []byte) error {
		_, err := parseQuarters(raw, symbol, types)
		return err
	})
	if err != nil {
		return nil, err
	}
	return parseQuarters(body, symbol, types)
}

func (y *Client) CachedQuarterly(symbol string, types []string) (map[string][]QuarterPoint, error) {
	body, err := y.c.GetCached("yahoo/quarterly-v2/" + symbol + ".json")
	if err == nil {
		var points map[string][]QuarterPoint
		if points, err = parseQuarters(body, symbol, types); err == nil {
			return points, nil
		}
	}
	// Keep periods from a single response. A metadata-only revenue series
	// cannot anchor a four-quarter window, even if the rest of v2 is present.
	body, legacyErr := y.c.GetCached("yahoo/quarterly/" + symbol + ".json")
	if legacyErr != nil {
		return nil, err
	}
	return parseQuarters(body, symbol, types)
}

func parseQuarters(body []byte, symbol string, types []string) (map[string][]QuarterPoint, error) {
	var r struct {
		Timeseries struct {
			Result []map[string]json.RawMessage `json:"result"`
		} `json:"timeseries"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("quarterly %s: %w", symbol, err)
	}
	out := map[string][]QuarterPoint{}
	for _, res := range r.Timeseries.Result {
		for _, t := range types {
			raw, ok := res["quarterly"+t]
			if !ok {
				continue
			}
			var vals []*reportedPoint
			if json.Unmarshal(raw, &vals) != nil {
				continue
			}
			for _, v := range vals {
				if v != nil && v.AsOfDate != "" && v.ReportedValue.Raw != nil {
					out[t] = append(out[t], QuarterPoint{v.AsOfDate, v.CurrencyCode, *v.ReportedValue.Raw})
				}
			}
		}
	}
	if len(out) == 0 || slices.Contains(types, "TotalRevenue") && len(out["TotalRevenue"]) == 0 {
		return nil, fmt.Errorf("quarterly %s: no usable quarterly observations for the requested series", symbol)
	}
	return out, nil
}
