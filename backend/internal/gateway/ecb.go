package gateway

import (
	"context"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"time"
)

// ECBRates contains the ECB's daily reference rates converted to units per US dollar.
type ECBRates struct {
	Date   string
	PerUSD map[string]float64
}

func (g *Gateway) ECBReferenceRates(ctx context.Context) (*ECBRates, error) {
	const url = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml"
	const key = "ecb/eurofxref-daily.xml"
	body, err := g.Browser.WithMaxAttempts(1).Get(ctx, url, key, time.Hour)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Older reference tables retain their original publication date. Callers
		// compare that date to the local quote before applying a fallback.
		cached, cacheErr := g.Browser.GetCached(key)
		if cacheErr != nil {
			return nil, err
		}
		body = cached
	}
	return parseECBReferenceRates(body, time.Now().UTC())
}

func parseECBReferenceRates(body []byte, now time.Time) (*ECBRates, error) {
	var envelope struct {
		Days []struct {
			Date  string `xml:"time,attr"`
			Rates []struct {
				Currency string `xml:"currency,attr"`
				Rate     string `xml:"rate,attr"`
			} `xml:"Cube"`
		} `xml:"Cube>Cube"`
	}
	if err := xml.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	if len(envelope.Days) != 1 {
		return nil, fmt.Errorf("ECB 日汇率表缺少唯一参考日")
	}
	day := envelope.Days[0]
	date, err := time.Parse(time.DateOnly, day.Date)
	if err != nil || day.Date > now.UTC().Format(time.DateOnly) || date.Weekday() == time.Saturday || date.Weekday() == time.Sunday {
		return nil, fmt.Errorf("ECB 参考日期无效：%q", day.Date)
	}
	rates := map[string]float64{"EUR": 1}
	for _, row := range day.Rates {
		v, err := strconv.ParseFloat(row.Rate, 64)
		if err == nil && v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			rates[row.Currency] = v
		}
	}
	dollars := rates["USD"]
	if dollars <= 0 {
		return nil, fmt.Errorf("ECB 缺少美元基准汇率")
	}
	for c, v := range rates {
		rates[c] = v / dollars
	}
	return &ECBRates{Date: day.Date, PerUSD: rates}, nil
}
