// Package gateway owns the process-wide upstream HTTP clients, shared rate limiters, and
// quote fallback chain so every subsystem (screen pipeline, manual refreshes, alerts, profile,
// calendar) coordinates on the same host budgets and disk cache.
package gateway

import (
	"context"
	"encoding/json"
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
	"stockscreener/internal/profile"
	"stockscreener/internal/yahoo"
)

// NasdaqBaseURL is overridable in tests.
var NasdaqBaseURL = "https://api.nasdaq.com"

const (
	yahooUA   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36"
	browserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"
	webUA     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126 Safari/537.36"
	wikiUA    = "StockScreener/0.1 (personal research tool)"
)

// Gateway holds shared, rate-limited clients for every free upstream source.
type Gateway struct {
	CacheDir  string
	SEC       *fetch.Client
	YahooHTTP *fetch.Client
	Yahoo     *yahoo.Client
	YahooFast *yahoo.Client // shares YahooHTTP's limiter & cache, fails fast on 429 for interactive refreshes
	Browser   *fetch.Client // Nasdaq API & browser-like JSON endpoints
	Web       *fetch.Client // HTTP/1.1 client for Google News / Translate / Wikidata
	Wiki      *fetch.Client // Wikimedia APIs
}

// New constructs one process-wide Gateway rooted at cfg.DataDir/cache.
func New(cfg config.Config) *Gateway {
	cache := filepath.Join(cfg.DataDir, "cache")
	secClient := fetch.New(cfg.SECUserAgent, cache, 7)
	yahooHTTP := fetch.New(yahooUA, cache, 4)
	browser := fetch.New(browserUA, cache, 3)
	web := fetch.New(webUA, cache, 4).HTTP1()
	wiki := fetch.New(wikiUA, cache, 2)
	return &Gateway{
		CacheDir:  cache,
		SEC:       secClient,
		YahooHTTP: yahooHTTP,
		Yahoo:     yahoo.New(yahooHTTP),
		YahooFast: yahoo.New(yahooHTTP.WithMaxAttempts(2)),
		Browser:   browser,
		Web:       web,
		Wiki:      wiki,
	}
}

// ProfileClients adapts the shared Gateway clients for package profile.
func (g *Gateway) ProfileClients() profile.Clients {
	return profile.Clients{
		SEC:   g.SEC,
		Web:   g.Web,
		Wiki:  g.Wiki,
		Yahoo: g.Yahoo,
	}
}

// NasdaqPrice fetches the latest US-listed stock price from Nasdaq's public quote API,
// used as a fallback when Yahoo Finance returns 429 Too Many Requests.
func (g *Gateway) NasdaqPrice(ctx context.Context, ticker string, maxAge time.Duration) (float64, error) {
	quote, err := g.NasdaqQuote(ctx, ticker, maxAge)
	return quote.Price, err
}

type NasdaqQuote struct {
	Price float64
	Date  string // regular-session US trading date, empty when unavailable
}

// NasdaqQuote prefers a dated regular-session quote for comparison with daily closes.
func (g *Gateway) NasdaqQuote(ctx context.Context, ticker string, maxAge time.Duration) (NasdaqQuote, error) {
	sym := nasdaqSymbol(ticker)
	u := fmt.Sprintf("%s/api/quote/%s/info?assetclass=stocks", NasdaqBaseURL, url.PathEscape(sym))
	hdr := http.Header{}
	hdr.Set("Accept", "application/json")
	hdr.Set("Origin", "https://www.nasdaq.com")
	hdr.Set("Referer", "https://www.nasdaq.com/")
	body, err := g.Browser.WithMaxAttempts(2).GetWith(ctx, u, "nasdaq/quote/"+sym+".json", maxAge, hdr)
	if err != nil {
		return NasdaqQuote{}, err
	}
	return parseNasdaqQuote(body, sym)
}

func parseNasdaqQuote(body []byte, sym string) (NasdaqQuote, error) {
	type trade struct {
		Price     string `json:"lastSalePrice"`
		Timestamp string `json:"lastTradeTimestamp"`
	}
	var resp struct {
		Data *struct {
			Primary      *trade `json:"primaryData"`
			Secondary    *trade `json:"secondaryData"`
			MarketStatus string `json:"marketStatus"`
		} `json:"data"`
		Status struct {
			RCode int `json:"rCode"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return NasdaqQuote{}, fmt.Errorf("解析 Nasdaq 报价失败: %w", err)
	}
	if resp.Data == nil || (resp.Status.RCode != 0 && resp.Status.RCode != http.StatusOK) {
		return NasdaqQuote{}, fmt.Errorf("Nasdaq 无 %s 报价（rCode=%d）", sym, resp.Status.RCode)
	}
	d := resp.Data
	// During extended hours primaryData is the active session; secondaryData is
	// the regular quote. Keep their timestamps paired with their own prices.
	trades := [2]*trade{d.Primary, d.Secondary}
	extended := extendedSession(d.MarketStatus)
	if extended {
		trades = [2]*trade{d.Secondary, d.Primary}
	}
	var fallback NasdaqQuote
	var extendedPrice float64
	for _, t := range trades {
		if t == nil {
			continue
		}
		price, err := ParseUSDPrice(t.Price)
		if err != nil {
			continue
		}
		if (extended && t == d.Primary) || extendedSession(t.Timestamp) {
			if extendedPrice == 0 {
				extendedPrice = price
			}
			continue
		}
		if date := nasdaqTradeDate(t.Timestamp); date != "" {
			return NasdaqQuote{Price: price, Date: date}, nil
		}
		if fallback.Price == 0 {
			fallback.Price = price
		}
	}
	if fallback.Price == 0 {
		fallback.Price = extendedPrice
	}
	if fallback.Price != 0 {
		return fallback, nil
	}
	return NasdaqQuote{}, fmt.Errorf("Nasdaq 返回的 %s 现价无效", sym)
}

var sessionPunctuation = strings.NewReplacer("-", "", " ", "")
var usEastern, _ = time.LoadLocation("America/New_York")

func extendedSession(s string) bool {
	s = sessionPunctuation.Replace(strings.ToLower(s))
	return strings.Contains(s, "premarket") || strings.Contains(s, "afterhours") || strings.Contains(s, "postmarket")
}

func nasdaqTradeDate(s string) string {
	// Nasdaq supplies the exchange's calendar day, sometimes followed by the
	// local execution time and ET (e.g. "Dec 11, 2026 4:00 PM ET").
	s = strings.Join(strings.Fields(s), " ")
	day, err := time.Parse(time.RFC3339, s)
	if err == nil {
		if usEastern == nil {
			return ""
		}
		day = day.In(usEastern)
	} else {
		for _, zone := range []string{" ET", " EST", " EDT"} {
			s = strings.TrimSuffix(s, zone)
		}
		for _, layout := range []string{
			time.DateOnly, "Jan 2, 2006", "January 2, 2006",
			"Jan 2, 2006 3:04 PM", "January 2, 2006 3:04 PM",
			"Jan 2, 2006 3:04:05 PM", "January 2, 2006 3:04:05 PM",
		} {
			if day, err = time.Parse(layout, s); err == nil {
				break
			}
		}
	}
	if err != nil || day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		return ""
	}
	minute := day.Hour()*60 + day.Minute()
	if strings.Contains(s, ":") && (minute < 9*60+30 || minute > 16*60) {
		return ""
	}
	return day.Format(time.DateOnly)
}

func nasdaqSymbol(ticker string) string {
	return strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(ticker)), "-", ".")
}

// ParseUSDPrice parses strings like "$1,234.56" or "42.0" into a positive float64.
func ParseUSDPrice(s string) (float64, error) {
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
