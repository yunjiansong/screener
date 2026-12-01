package yahoo

import (
	"maps"
	"testing"
	"time"
)

func TestParseMarketCaps(t *testing.T) {
	body := []byte(`{"timeseries":{"result":[
	{"quarterlyMarketCap":[
	{"asOfDate":"2024-06-30","currencyCode":"USD","reportedValue":{"raw":140}},
	{"asOfDate":"2024-03-31","currencyCode":"USD","reportedValue":{"raw":130}},
	{"asOfDate":"2024-07-31","currencyCode":"EUR","reportedValue":{"raw":500}}]},
	{"monthlyMarketCap":[null,
	{"asOfDate":"2024-06-30","currencyCode":"USD","reportedValue":{"raw":140}},
	{"asOfDate":"2024-07-31","currencyCode":"USD","reportedValue":{"raw":150}},
	{"asOfDate":"2024-03-31","currencyCode":"USD","reportedValue":{"raw":132}},
	{"asOfDate":"2024-08-20","currencyCode":"USD","reportedValue":{"raw":200}},
	{"asOfDate":"2024-09-31","currencyCode":"USD","reportedValue":{"raw":200}},
	{"asOfDate":"2025-06-30","currencyCode":"USD","reportedValue":{"raw":300}},
	{"asOfDate":"2024-02-29","currencyCode":"USD","reportedValue":{"raw":0}}]},
	{"annualMarketCap":[{"asOfDate":"2021-12-31","currencyCode":"USD","reportedValue":{"raw":100}}]}]}}`)
	now := time.Date(2024, 8, 25, 0, 0, 0, 0, time.UTC)
	got, err := parseMarketCaps(body, now)
	want := map[string]float64{"2021-12": 100, "2024-06": 140, "2024-07": 150}
	if err != nil || !maps.Equal(got.ByMonth, want) || got.Latest == nil || *got.Latest != (MarketCap{"2024-06-30", 140}) {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestMarketCapWithOnlyOldHistory(t *testing.T) {
	body := []byte(`{"timeseries":{"result":[{"annualMarketCap":[{"asOfDate":"2018-02-28","currencyCode":"USD","reportedValue":{"raw":100}}]}]}}`)
	caps, err := parseMarketCaps(body, time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC))
	if err != nil || caps.Latest != nil || caps.ByMonth["2018-02"] != 100 {
		t.Fatalf("got %+v, err %v", caps, err)
	}
}
