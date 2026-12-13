package yahoo

import (
	"fmt"
	"testing"
	"time"
)

func TestRegularPriceDateUsesExchangeCalendarAndNotMonthlyBar(t *testing.T) {
	ts := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC).Unix()
	cases := []struct {
		name, meta string
		wantPrice  float64
		wantDate   string
	}{
		{"New York", fmt.Sprintf(`"regularMarketPrice":95.65,"regularMarketTime":%d,"exchangeTimezoneName":"America/New_York","gmtoffset":0`, ts), 95.65, "2026-12-11"},
		{"UTC", fmt.Sprintf(`"regularMarketPrice":95.65,"regularMarketTime":%d,"exchangeTimezoneName":"UTC"`, ts), 95.65, "2026-12-12"},
		{"numeric timezone", fmt.Sprintf(`"regularMarketPrice":95.65,"regularMarketTime":%d,"gmtoffset":-18000`, ts), 95.65, "2026-12-11"},
		{"unknown timezone", fmt.Sprintf(`"regularMarketPrice":95.65,"regularMarketTime":%d,"exchangeTimezoneName":"invalid"`, ts), 95.65, ""},
		{"timestamp missing", `"regularMarketPrice":95.65,"exchangeTimezoneName":"America/New_York"`, 95.65, ""},
		{"price from monthly bar", fmt.Sprintf(`"regularMarketTime":%d,"exchangeTimezoneName":"America/New_York"`, ts), 80, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"chart":{"result":[{"meta":{%s},"timestamp":[1796083200],"indicators":{"quote":[{"close":[80]}]}}]}}`, tc.meta)
			ch, err := parseChart([]byte(body), "TEST", "1mo")
			if err != nil {
				t.Fatal(err)
			}
			if ch.Price != tc.wantPrice || ch.PriceDate != tc.wantDate {
				t.Fatalf("price %v dated %q; want %v dated %q", ch.Price, ch.PriceDate, tc.wantPrice, tc.wantDate)
			}
		})
	}
}
