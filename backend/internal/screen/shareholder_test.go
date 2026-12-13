package screen

import (
	"math"
	"strings"
	"testing"

	"stockscreener/internal/model"
)

func shareholderRows(t *testing.T, c *model.Company, v *Valuation, fx float64) map[string]Metric {
	t.Helper()
	for _, group := range analyze(c, v, fx).Groups {
		if group.Title == "股东回报与稀释" {
			rows := map[string]Metric{}
			for _, m := range group.Metrics {
				rows[m.Name] = m
			}
			return rows
		}
	}
	t.Fatal("missing shareholder analysis")
	return nil
}

func checkReturn(t *testing.T, rows map[string]Metric, name string, want *float64) {
	t.Helper()
	row, ok := rows[name]
	if !ok {
		t.Fatalf("missing row %q", name)
	}
	if want == nil {
		if row.Value != nil {
			t.Errorf("%s = %g, want unknown", name, *row.Value)
		}
	} else if row.Value == nil || math.Abs(*row.Value-*want) > 1e-10 {
		t.Errorf("%s = %v, want %g", name, row.Value, *want)
	}
}

func TestShareholderCashAndOwnership(t *testing.T) {
	f := model.F
	for _, tc := range []struct {
		name                          string
		current                       float64 // millions of shares; prior = 100
		issued, netBuyback, netPayout *float64
	}{
		{"flat shares, issuance unknown", 100, nil, nil, nil},
		{"normal repurchase", 90, f(0), f(0.10), f(0.12)},
		{"cash issuance exceeds repurchases", 105, f(150e6), f(-0.05), f(-0.03)},
		{"noncash acquisition increases shares", 115, f(0), f(0.10), f(0.12)},
		{"offsetting issuance disclosed", 100, f(100e6), f(0), f(0.02)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			y := model.Year{End: "2025-12-31", Buyback: f(100e6), Dividends: f(20e6), ShareIssuance: tc.issued,
				SBC: f(200e6), FCF: f(200e6), ShareComparison: &model.ShareComparison{Basis: "outstanding", Prior: 100, Current: tc.current}}
			rows := shareholderRows(t, &model.Company{Years: []model.Year{y}}, &Valuation{MarketCapUSD: 1e9}, 1)
			checkReturn(t, rows, "毛现金分配收益率", f(0.12))
			checkReturn(t, rows, "分红收益率", f(0.02))
			checkReturn(t, rows, "毛回购收益率", f(0.10))
			checkReturn(t, rows, "期末在外股数同比", f(tc.current/100-1))
			checkReturn(t, rows, "净回购收益率（现金口径）", tc.netBuyback)
			checkReturn(t, rows, "净股东收益率（现金口径）", tc.netPayout)
			checkReturn(t, rows, "现金回购 / 股权激励费用", f(0.5))
			if rows["现金回购 / 股权激励费用"].Tone != "" || rows["毛现金分配收益率"].Tone != "" {
				t.Fatal("a cash flow or an expense ratio was graded as ownership accretion")
			}
		})
	}
}

func TestShareholderMissingAndFX(t *testing.T) {
	f := model.F
	y := model.Year{End: "2025-12-31", Buyback: f(700), Dividends: f(140), ShareIssuance: f(70), FCF: f(700)}
	c := &model.Company{Currency: "CNY", Years: []model.Year{y}}
	v := &Valuation{MarketCapUSD: 1000}
	rows := shareholderRows(t, c, v, 7)
	checkReturn(t, rows, "毛现金分配收益率", f(0.12))
	checkReturn(t, rows, "净股东收益率（现金口径）", f(0.11))
	for _, input := range []*Valuation{nil, {MarketCapUSD: 1000, MarketCapEstimated: true}} {
		checkReturn(t, shareholderRows(t, c, input, 7), "毛现金分配收益率", nil)
	}
	checkReturn(t, shareholderRows(t, c, v, 0), "毛现金分配收益率", nil)
	y.Dividends = nil
	c.Years[0] = y
	rows = shareholderRows(t, c, v, 7)
	checkReturn(t, rows, "毛回购收益率", f(0.10))
	checkReturn(t, rows, "净回购收益率（现金口径）", f(0.09))
	checkReturn(t, rows, "毛现金分配收益率", nil)
	checkReturn(t, rows, "回购 + 分红 / FCF", nil)
	checkReturn(t, rows, "净股东收益率（现金口径）", nil)
	y.Buyback, y.Dividends = nil, f(140)
	c.Years[0] = y
	rows = shareholderRows(t, c, v, 7)
	checkReturn(t, rows, "分红收益率", f(0.02))
	checkReturn(t, rows, "毛现金分配收益率", nil)
	y.Buyback, y.Dividends, y.ShareIssuance = f(0), f(0), f(0)
	c.Years[0] = y
	rows = shareholderRows(t, c, v, 7)
	checkReturn(t, rows, "净股东收益率（现金口径）", f(0))
	y.Buyback = f(-100)
	c.Years[0] = y
	checkReturn(t, shareholderRows(t, c, v, 7), "毛现金分配收益率", nil)
}

func TestShareholderLatestPeriodAndLegacyShares(t *testing.T) {
	y := model.Year{End: "2025-12-31", Buyback: model.F(100), Dividends: model.F(20), Shares: model.F(100),
		ShareComparison: &model.ShareComparison{Basis: "basicAverage", Prior: 100, Current: 99}}
	c := &model.Company{Years: []model.Year{y}}
	v := &Valuation{MarketCapUSD: 1000}
	rows := shareholderRows(t, c, v, 1)
	checkReturn(t, rows, "加权平均股数同比（近似）", model.F(-0.01))
	checkReturn(t, rows, "期末在外股数同比", nil)
	// Yahoo stores the last annual weighted count on a newer TTM for other modules.
	// TTM history stays nil where TTM lacks the item, while headline summary values fall back
	// to the latest disclosed annual report with explicit period attribution.
	c.TTM = []model.Year{{End: "2026-06-30", TTM: true, Source: "yahoo", Shares: y.Shares}}
	rows = shareholderRows(t, c, v, 1)
	checkReturn(t, rows, "加权平均股数同比（近似）", model.F(-0.01))
	if rows["加权平均股数同比（近似）"].AsOf != "2025-12-31" {
		t.Errorf("fallback AsOf on weighted shares = %s, want 2025-12-31", rows["加权平均股数同比（近似）"].AsOf)
	}
	for _, tc := range []struct {
		name string
		want float64
	}{
		{"分红收益率", 0.02},
		{"毛回购收益率", 0.10},
		{"毛现金分配收益率", 0.12},
	} {
		checkReturn(t, rows, tc.name, model.F(tc.want))
		if rows[tc.name].AsOf != "2025-12-31" || !strings.Contains(rows[tc.name].Note, "2025-12-31") {
			t.Errorf("%s expected 2025-12-31 fallback attribution, got AsOf=%q Note=%q", tc.name, rows[tc.name].AsOf, rows[tc.name].Note)
		}
	}
	for _, name := range []string{"期末在外股数同比", "净回购收益率（现金口径）", "净股东收益率（现金口径）"} {
		checkReturn(t, rows, name, nil)
		if !strings.Contains(rows[name].AsOf, "2026-06-30") {
			t.Errorf("current period on %s = %s", name, rows[name].AsOf)
		}
	}
	history := rows["加权平均股数同比（近似）"].Series
	if len(history) != 2 || history[0].V == nil || history[1].V != nil {
		t.Fatalf("expected historical proxy followed by an unknown TTM: %+v", history)
	}
	// When TTM discloses exact period-end shares, do not fall back to an older weighted proxy.
	c.TTM[0].ShareComparison = &model.ShareComparison{Basis: "outstanding", Prior: 100, Current: 95}
	rows = shareholderRows(t, c, v, 1)
	checkReturn(t, rows, "期末在外股数同比", model.F(-0.05))
	if !strings.Contains(rows["期末在外股数同比"].AsOf, "2026-06-30") {
		t.Errorf("TTM outstanding AsOf = %s", rows["期末在外股数同比"].AsOf)
	}
	checkReturn(t, rows, "加权平均股数同比（近似）", nil)
	if !strings.Contains(rows["加权平均股数同比（近似）"].AsOf, "2026-06-30") {
		t.Errorf("suppressed weighted proxy AsOf = %s", rows["加权平均股数同比（近似）"].AsOf)
	}
}

func TestShareholderCommonStockCash(t *testing.T) {
	common := &model.CommonStockCash{Proceeds: 30, Repurchases: 100}
	c := &model.Company{Years: []model.Year{{End: "2025-12-31", Buyback: model.F(110), Dividends: model.F(25), CommonStockCash: common}}}
	v := &Valuation{MarketCapUSD: 1000}
	rows := shareholderRows(t, c, v, 1)
	checkReturn(t, rows, "毛现金分配收益率", model.F(0.135))
	checkReturn(t, rows, "净回购收益率（现金口径）", model.F(0.07))
	checkReturn(t, rows, "净股东收益率（现金口径）", nil)
	common.Dividends = model.F(20)
	rows = shareholderRows(t, c, v, 1)
	checkReturn(t, rows, "净股东收益率（现金口径）", model.F(0.09))
	if !strings.Contains(rows["净股东收益率（现金口径）"].Note, "普通股") {
		t.Fatal("cash flow scope missing")
	}
}
