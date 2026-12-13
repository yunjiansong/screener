package screen

import (
	"strings"
	"testing"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
	"stockscreener/internal/yahoo"
)

func TestNetCashProvedByTotalLiabilities(t *testing.T) {
	f := model.F
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		y    model.Year
		want bool
	}{
		{"covered", model.Year{Cash: f(120), ShortInvestments: f(80), Liabilities: f(90)}, true},
		{"exactly covered", model.Year{Cash: f(100), Liabilities: f(100)}, true},
		{"insufficient", model.Year{Cash: f(80), ShortInvestments: f(60), Liabilities: f(100)}, false},
		{"no cash", model.Year{Liabilities: f(90)}, false},
		{"no liabilities", model.Year{Cash: f(120)}, false},
		{"invalid", model.Year{Cash: f(120), Liabilities: f(-1)}, false},
		{"conflicting totals", model.Year{Cash: f(120), Liabilities: f(100), CurLiab: f(110)}, false},
		{"restricted amount unknown", model.Year{Cash: f(120), Liabilities: f(90), CashIncludesRestricted: true}, false},
		{"does not override actual debt", model.Year{Cash: f(120), Debt: f(240), Liabilities: f(90)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.y.End, tc.y.FCF = "2025-12-31", f(10)
			c := &model.Company{Years: []model.Year{tc.y}}
			q, checks := quality(c, config.Default().Quality, now)
			if (q.NetCashFloor != nil) != tc.want || q.NetCash != tc.want || tc.y.Debt == nil && (q.NetDebtToFCF != nil || c.Latest().Debt != nil) {
				t.Fatalf("inconsistent balance %+v", q)
			}
			for _, ch := range checks {
				if ch.Name == "净债务/平均FCF" && (ch.Pass != tc.want || tc.want && !strings.Contains(ch.Value, "总负债")) {
					t.Fatalf("incorrect check %+v", ch)
				}
			}
		})
	}
}

func TestADSMarketCapRequiresFilingAndListedUnit(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	f := model.F
	share := &model.ShareComparison{Current: 400, CurrentEnd: "2025-12-31", Basis: "outstanding", Accession: "0001234567-26-000001", OrdinaryPerADS: 4}
	c := &model.Company{Currency: "CNY", Years: []model.Year{{End: share.CurrentEnd, Cash: f(120), Liabilities: f(90), Revenue: f(200), Minority: f(4), Shares: f(500), ShareComparison: share, FCF: f(10)}},
		CashHistory: map[string][]model.CashReport{share.CurrentEnd: {{Filed: "2026-04-29", FCF: f(10)}}}}
	ch := &yahoo.Chart{Currency: "USD", Price: 25, PriceDate: "2026-12-11"}
	for i := 0; i < 48; i++ {
		ch.Bars = append(ch.Bars, yahoo.Bar{Date: now.AddDate(0, i-47, 0).Format(time.DateOnly), Close: 25})
	}
	m := &Market{Chart: ch, FXSpot: 5}
	e := Evaluate(c, m, config.Default(), now)
	if e.Quote.Cap != 2500 || !e.Quote.CapEstimated || e.Valuation == nil || e.Valuation.MarketCapUSD != 2500 || !e.Valuation.MarketCapEstimated || !strings.Contains(e.Valuation.MarketCapBasis, "4 股/ADS") {
		t.Fatalf("wrong conversion %+v", e.Quote)
	}
	approx(t, "conservative credit", e.Valuation.CashCredit, (120-90-200*0.03-4)*0.5/5)
	for _, p := range e.Valuation.Series {
		if p.ReportedCapUSD != 0 {
			t.Fatal("inferred cap marked as observed")
		}
	}
	m.MarketCaps.Latest = &yahoo.MarketCap{AsOf: "2026-11-30", Value: 3200}
	reported := Evaluate(c, m, config.Default(), now)
	if reported.Valuation.MarketCapEstimated || reported.Valuation.MarketCapUSD != 3200 || reported.Quote.CapEstimated {
		t.Fatal("reported cap must take priority")
	}
	m.MarketCaps.Latest = nil
	for _, tc := range []struct {
		currency, date, basis string
		ratio                 float64
	}{
		{"USD", "2026-12-11", "dilutedAverage", 4},
		{"USD", "2026-12-11", "outstanding", 0},
		{"HKD", "2026-12-11", "outstanding", 4},
		{"USD", "2026-04-28", "outstanding", 4},
		{"USD", "2027-09-11", "outstanding", 4},
		{"USD", "", "outstanding", 4},
	} {
		ch.Currency, ch.PriceDate, share.Basis, share.OrdinaryPerADS = tc.currency, tc.date, tc.basis, tc.ratio
		bad := Evaluate(c, m, config.Default(), now)
		if bad.Quote.Cap != 0 || bad.Valuation != nil {
			t.Fatalf("ineligible share count accepted for %+v", tc)
		}
	}
}
