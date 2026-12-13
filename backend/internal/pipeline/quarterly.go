package pipeline

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"stockscreener/internal/fetch"
	"stockscreener/internal/model"
	"stockscreener/internal/sec"
	"stockscreener/internal/yahoo"
)

// Foreign private issuers (20-F / 40-F) file no 10-Q, so SEC data stops at the annual report.
// Their quarterly results are only in 6-K press releases (no XBRL). Yahoo's quarterly
// fundamentals cover them; summing the latest four quarters gives a trailing-twelve-month
// period, in the company's reporting currency. Yahoo keeps about five quarters, so only the
// latest TTM can be built; the two earlier 12-month periods stay fiscal years.

var quarterTypes = []string{
	"TotalRevenue", "GrossProfit", "OperatingIncome", "NetIncome", "OperatingCashFlow",
	"CapitalExpenditure", "FreeCashFlow", "CashCashEquivalentsAndShortTermInvestments", "CurrentDebt", "LongTermDebt",
	"StockholdersEquity", "StockBasedCompensation", "RestrictedCash", "OtherShortTermInvestments", "MinorityInterest",
	"AccountsPayable", "Inventory", "ChangeInPayable", "ChangeInInventory", "RepurchaseOfCapitalStock", "DilutedAverageShares", "InterestExpense",
	"DepreciationAndAmortization", "DepreciationAmortizationDepletion", "ResearchAndDevelopment", "SellingGeneralAndAdministration",
	"PretaxIncome", "TaxProvision", "CashDividendsPaid", "CommonStockDividendPaid", "IssuanceOfCapitalStock", "CommonStockIssuance", "CommonStockPayments",
	"TotalAssets", "CurrentAssets", "CurrentLiabilities", "TotalLiabilitiesNetMinorityInterest", "RetainedEarnings",
	"AccountsReceivable", "Goodwill", "OtherIntangibleAssets", "GoodwillAndOtherIntangibleAssets",
	"OrdinarySharesNumber", "ShareIssued", "BasicAverageShares",
}

func yahooTTM(ctx context.Context, yc *yahoo.Client, filings *fetch.Client, c *model.Company, maxAge time.Duration, overrides ...model.QuarterOverride) (*model.Year, error) {
	if len(c.Years) == 0 {
		return nil, fmt.Errorf("no annual data")
	}
	q, err := yc.Quarterly(ctx, c.Ticker, quarterTypes, maxAge)
	if err != nil {
		q, err = yc.CachedQuarterly(c.Ticker, quarterTypes)
		if err != nil {
			return nil, err
		}
	}
	return filingPeriod(ctx, filings, c, q, overrides...)
}

func filingPeriod(ctx context.Context, filings *fetch.Client, c *model.Company, q map[string][]yahoo.QuarterPoint, overrides ...model.QuarterOverride) (*model.Year, error) {
	y, err := quarterlyPeriod(c, q, overrides...)
	if err != nil {
		return y, err
	}
	if filings != nil && (y.DataIssue != "" || y.SBC == nil || y.RestrictedCash == nil) {
		enrichFromSixK(ctx, filings, c, q, y.End, overrides...)
		y, err = quarterlyPeriod(c, q, overrides...)
		if err != nil {
			return y, err
		}
	}
	// If the latest 4-quarter window still lacks verifiable CapEx, try the prior
	// 4-quarter window (next-newest TTM) before giving up on TTM.
	if y.DataIssue != "" {
		if prevQ, prevEnd, ok := priorQuarterWindow(c, q, y.End); ok {
			if filings != nil {
				enrichFromSixK(ctx, filings, c, prevQ, prevEnd, overrides...)
			}
			if py, perr := quarterlyPeriod(c, prevQ, overrides...); perr == nil && py.DataIssue == "" {
				y = py
			}
		}
	}
	// Field-level fallback to prior available period for non-blocking fields (SBC, RestrictedCash).
	applyPriorFieldFallback(c, q, y)
	return y, nil
}

func enrichFromSixK(ctx context.Context, filings *fetch.Client, c *model.Company, q map[string][]yahoo.QuarterPoint, endDate string, overrides ...model.QuarterOverride) {
	lookup, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	dates := map[string]bool{}
	for _, v := range q["TotalRevenue"] {
		if v.Currency == c.Currency && v.End <= endDate {
			dates[v.End] = true
		}
	}
	var ends []string
	for date := range dates {
		ends = append(ends, date)
	}
	slices.Sort(ends)
	if len(ends) == 0 {
		return
	}
	window := ends[max(0, len(ends)-4):]
	if c.QuarterFacts == nil {
		c.QuarterFacts = map[string]model.QuarterOverride{}
	}
	for _, end := range window {
		cur := c.QuarterFacts[end]
		hasCapex := cur.Capex != nil || slices.ContainsFunc(overrides, func(o model.QuarterOverride) bool { return o.End == end && o.Capex != nil })
		hasSBC := cur.SBC != nil || slices.ContainsFunc(overrides, func(o model.QuarterOverride) bool { return o.End == end && o.SBC != nil })
		needRC := end == endDate && cur.RestrictedCash == nil && !slices.ContainsFunc(overrides, func(o model.QuarterOverride) bool { return o.End == end && o.RestrictedCash != nil })
		if hasCapex && hasSBC && !needRC {
			continue
		}
		o, ok := sec.FilingQuarterFacts(lookup, filings, c.CIK, end, c.Currency)
		if !ok {
			continue
		}
		cur.End = o.End
		if cur.Source == "" {
			cur.Source = o.Source
		}
		if cur.Capex == nil && o.Capex != nil {
			cur.Capex = o.Capex
		}
		if cur.SBC == nil && o.SBC != nil {
			cur.SBC = o.SBC
		}
		if cur.RestrictedCash == nil && o.RestrictedCash != nil {
			cur.RestrictedCash = o.RestrictedCash
		}
		c.QuarterFacts[end] = cur
	}
}

// priorQuarterWindow trims the latest quarter from q so quarterlyPeriod can build the
// next-newest 4-quarter TTM window when the latest quarter lacks verifiable CapEx.
func priorQuarterWindow(c *model.Company, q map[string][]yahoo.QuarterPoint, latestEnd string) (map[string][]yahoo.QuarterPoint, string, bool) {
	if len(c.Years) == 0 {
		return nil, "", false
	}
	fyEnd := c.Years[len(c.Years)-1].End
	trimmed := make(map[string][]yahoo.QuarterPoint, len(q))
	for k, pts := range q {
		var kept []yahoo.QuarterPoint
		for _, p := range pts {
			if p.End < latestEnd {
				kept = append(kept, p)
			}
		}
		if len(kept) > 0 {
			trimmed[k] = kept
		}
	}
	var prevEnd string
	for _, p := range trimmed["TotalRevenue"] {
		if p.Currency == c.Currency && p.End > prevEnd {
			prevEnd = p.End
		}
	}
	if prevEnd == "" || prevEnd <= fyEnd {
		return nil, "", false
	}
	return trimmed, prevEnd, true
}

// applyPriorFieldFallback fills missing non-blocking TTM fields (SBC, RestrictedCash)
// from the next-newest available period (prior quarter or latest audited annual report).
func applyPriorFieldFallback(c *model.Company, q map[string][]yahoo.QuarterPoint, y *model.Year) {
	if y == nil || len(c.Years) == 0 {
		return
	}
	fy := c.Years[len(c.Years)-1]
	if y.SBC == nil && fy.SBC != nil && *fy.SBC >= 0 {
		y.SBC = model.F(*fy.SBC)
	}
	if y.RestrictedCash == nil {
		// Try the most recent earlier quarter from Yahoo, then fall back to the latest annual report.
		var latestRC *yahoo.QuarterPoint
		for _, p := range q["RestrictedCash"] {
			if p.Currency == c.Currency && p.End < y.End {
				if latestRC == nil || p.End > latestRC.End {
					cp := p
					latestRC = &cp
				}
			}
		}
		if latestRC != nil {
			y.RestrictedCash = model.F(latestRC.Value)
		} else if fy.RestrictedCash != nil {
			y.RestrictedCash = model.F(*fy.RestrictedCash)
		}
	}
}

func quarterlyPeriod(c *model.Company, q map[string][]yahoo.QuarterPoint, overrides ...model.QuarterOverride) (*model.Year, error) {
	fy := c.Years[len(c.Years)-1]
	pick := func(t string) []yahoo.QuarterPoint {
		var xs []yahoo.QuarterPoint
		for _, p := range q[t] {
			if p.Currency == c.Currency || (isShareField(t) && p.Currency == "") {
				xs = append(xs, p)
			}
		}
		slices.SortFunc(xs, func(a, b yahoo.QuarterPoint) int { return cmpStr(a.End, b.End) })
		return xs
	}
	rev := pick("TotalRevenue")
	if len(rev) < 4 {
		return nil, fmt.Errorf("Yahoo 季度收入不足 4 个季度（%s）", c.Currency)
	}
	end := rev[len(rev)-1].End
	if end <= fy.End {
		return nil, fmt.Errorf("Yahoo 最新季度 %s 不晚于年报 %s", end, fy.End)
	}
	day := func(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }
	// sum4 adds the four quarters ending at end, which must be consecutive (~3 months apart).
	sum4 := func(t string) *float64 {
		xs := pick(t)
		i := slices.IndexFunc(xs, func(p yahoo.QuarterPoint) bool { return p.End == end })
		if i < 3 {
			return nil
		}
		for j := i - 3; j <= i; j++ {
			if xs[j].End != rev[len(rev)-1-i+j].End {
				return nil
			}
			if j > i-3 {
				days := day(xs[j].End).Sub(day(xs[j-1].End)).Hours() / 24
				if days < 70 || days > 110 {
					return nil
				}
			}
		}
		span := day(xs[i].End).Sub(day(xs[i-3].End)).Hours() / 24
		if span < 250 || span > 300 {
			return nil
		}
		s := 0.0
		for _, p := range xs[i-3 : i+1] {
			s += p.Value
		}
		return &s
	}
	at := func(t string) *float64 {
		xs := pick(t)
		if len(xs) > 0 && xs[len(xs)-1].End == end {
			v := xs[len(xs)-1].Value
			return &v
		}
		return nil
	}
	y := model.Year{End: end, TTM: true, Source: "yahoo", Revenue: sum4("TotalRevenue"), GrossProfit: sum4("GrossProfit"),
		OpIncome: sum4("OperatingIncome"), NetIncome: sum4("NetIncome"), OCF: sum4("OperatingCashFlow")}
	switch {
	case y.Revenue == nil:
		return nil, fmt.Errorf("Yahoo 的季度收入不是连续 4 个季度")
	case len(pick("OperatingCashFlow")) == 0:
		return nil, fmt.Errorf("Yahoo 没有这家公司的季度现金流（截至 %s 的季度只有利润表），算不出最新 12 个月的 FCF", end)
	case y.OCF == nil:
		return nil, fmt.Errorf("Yahoo 的季度经营现金流不是连续 4 个季度")
	}
	// Units sanity check against the SEC annual report (catches ADS/thousands mix-ups).
	if fy.Revenue != nil && *fy.Revenue > 0 {
		if r := *y.Revenue / *fy.Revenue; r < 0.5 || r > 2 {
			return nil, fmt.Errorf("Yahoo TTM 收入是年报的 %.2f 倍，口径可疑", r)
		}
	}
	// Merge individual quarters before deriving totals; a reported zero is valid.
	verified := map[string]model.QuarterOverride{}
	for _, o := range overrides {
		verified[o.End] = o
	}
	point := func(field, date string) *float64 {
		for _, p := range pick(field) {
			if p.End == date {
				return model.F(p.Value)
			}
		}
		return nil
	}
	var capexTotal, sbcTotal float64
	completeSBC := true
	for _, q := range rev[len(rev)-4:] {
		capex, sbc := point("CapitalExpenditure", q.End), point("StockBasedCompensation", q.End)
		if capex == nil {
			f, o := point("FreeCashFlow", q.End), point("OperatingCashFlow", q.End)
			if f != nil && o != nil && *o > *f {
				capex = model.F(*o - *f)
			}
		}
		if sec, ok := c.QuarterFacts[q.End]; ok {
			if sec.Capex != nil {
				capex = sec.Capex
				if sec.Source != "" && verified[q.End].Capex == nil {
					y.FilingCapex = append(y.FilingCapex, sec)
				}
			}
			if sec.SBC != nil {
				sbc = sec.SBC
			}
		}
		if o, ok := verified[q.End]; ok {
			y.Overrides = append(y.Overrides, o)
			if o.Capex != nil {
				capex = o.Capex
			}
			if o.SBC != nil {
				sbc = o.SBC
			}
		}
		if capex == nil {
			y.MissingCapex = append(y.MissingCapex, q.End)
		} else {
			capexTotal += math.Abs(*capex)
		}
		if sbc == nil {
			completeSBC = false
		} else {
			sbcTotal += *sbc
		}
		if q.End == end {
			y.QuarterSBC = sbc
		}
	}
	if len(y.MissingCapex) > 0 {
		y.DataIssue = "近四季中存在未披露可核验资本开支的季度，暂停估值。请核对 SEC 6-K / 20-F。"
	} else {
		y.Capex = model.F(capexTotal)
		y.FCF = model.F(*y.OCF - capexTotal)
	}
	if completeSBC {
		y.SBC = model.F(sbcTotal)
	}
	y.Cash = at("CashCashEquivalentsAndShortTermInvestments")
	cur, lt := at("CurrentDebt"), at("LongTermDebt")
	if cur != nil && lt != nil {
		y.Debt = model.F(*cur + *lt)
	}
	y.Interest = sum4("InterestExpense")
	y.RestrictedCash, y.ShortInvestments, y.Minority = at("RestrictedCash"), at("OtherShortTermInvestments"), at("MinorityInterest")
	if sec := c.QuarterFacts[end]; sec.RestrictedCash != nil {
		y.RestrictedCash = sec.RestrictedCash
	}
	if o := verified[end]; o.RestrictedCash != nil {
		y.RestrictedCash = o.RestrictedCash
	}
	y.Inventory, y.Payables = at("Inventory"), at("AccountsPayable")
	y.PayablesChange, y.InventoryChange = sum4("ChangeInPayable"), sum4("ChangeInInventory")
	y.DA = firstVal(sum4("DepreciationAndAmortization"), sum4("DepreciationAmortizationDepletion"))
	y.RD = sum4("ResearchAndDevelopment")
	y.SGA = sum4("SellingGeneralAndAdministration")
	y.Pretax = sum4("PretaxIncome")
	y.Tax = sum4("TaxProvision")
	y.Buyback = firstVal(outflow(sum4("RepurchaseOfCapitalStock")), outflow(sum4("CommonStockPayments")))
	y.Dividends = firstVal(outflow(sum4("CashDividendsPaid")), outflow(sum4("CommonStockDividendPaid")))
	y.ShareIssuance = inflow(sum4("IssuanceOfCapitalStock"))
	if y.ShareIssuance == nil {
		proceeds := inflow(sum4("CommonStockIssuance"))
		repurchases := firstVal(outflow(sum4("CommonStockPayments")), outflow(sum4("RepurchaseOfCapitalStock")))
		if proceeds != nil && repurchases != nil {
			y.CommonStockCash = &model.CommonStockCash{
				Proceeds:    *proceeds,
				Repurchases: *repurchases,
				Dividends:   outflow(sum4("CommonStockDividendPaid")),
			}
		}
	}
	balance := func(date string) (float64, float64, bool) {
		var vals []float64
		for _, k := range []string{"CashCashEquivalentsAndShortTermInvestments", "CurrentDebt", "LongTermDebt"} {
			points := pick(k)
			i := slices.IndexFunc(points, func(p yahoo.QuarterPoint) bool { return p.End == date })
			if i < 0 {
				return 0, 0, false
			}
			vals = append(vals, points[i].Value)
		}
		debt := vals[1] + vals[2]
		return vals[0] - debt, debt, true
	}
	streak := 0
	for i := len(rev) - 1; i >= len(rev)-2; i-- {
		n, d, ok := balance(rev[i].End)
		prev, old, prior := balance(rev[i-1].End)
		if !ok || !prior || prev <= 0 {
			break
		}
		delta := n/prev - 1
		if i == len(rev)-1 {
			y.NetCashQoQ = model.F(delta)
		}
		if delta >= -0.10 || d <= old {
			break
		}
		streak++
	}
	y.CashStress = streak == 2
	y.Equity = at("StockholdersEquity")
	y.Assets = at("TotalAssets")
	y.CurAssets = at("CurrentAssets")
	y.CurLiab = at("CurrentLiabilities")
	y.Retained = at("RetainedEarnings")
	y.Receivables = at("AccountsReceivable")
	y.Goodwill = at("Goodwill")
	y.Intangibles = at("OtherIntangibleAssets")
	if y.Goodwill == nil && y.Intangibles == nil {
		y.Intangibles = at("GoodwillAndOtherIntangibleAssets")
	}
	y.Liabilities = at("TotalLiabilitiesNetMinorityInterest")
	if y.Liabilities == nil && y.Assets != nil && y.Equity != nil {
		y.Liabilities = model.F(*y.Assets - *y.Equity)
	}
	for _, p := range slices.Backward(pick("TotalAssets")) {
		gap := day(end).Sub(day(p.End)).Hours() / 24
		if gap > 350 && gap < 380 && p.Value > 0 {
			y.PriorAssets = model.F(p.Value)
			break
		}
	}
	if len(rev) >= 8 {
		prior4 := rev[len(rev)-8 : len(rev)-4]
		if gap := day(end).Sub(day(prior4[3].End)).Hours() / 24; gap > 350 && gap < 380 {
			validPrior := true
			for k := 1; k < 4; k++ {
				days := day(prior4[k].End).Sub(day(prior4[k-1].End)).Hours() / 24
				if days < 70 || days > 110 {
					validPrior = false
					break
				}
			}
			span := day(prior4[3].End).Sub(day(prior4[0].End)).Hours() / 24
			if validPrior && span >= 250 && span <= 300 {
				s := 0.0
				for _, p := range prior4 {
					s += p.Value
				}
				if s > 0 {
					y.PriorRevenue = model.F(s)
				}
			}
		}
	}
	for _, sf := range []string{"DilutedAverageShares", "BasicAverageShares"} {
		if s := at(sf); s != nil && *s > 0 {
			y.Shares = s
			break
		}
	}
	// Yahoo share counts stay on their own basis; do not combine them with SEC share counts.
	for _, cand := range []struct{ field, basis string }{
		{"OrdinarySharesNumber", "outstanding"},
		{"ShareIssued", "outstanding"},
		{"BasicAverageShares", "basicAverage"},
		{"DilutedAverageShares", "dilutedAverage"},
	} {
		xs := pick(cand.field)
		if len(xs) == 0 || xs[len(xs)-1].End != end || xs[len(xs)-1].Value <= 0 {
			continue
		}
		a := xs[len(xs)-1]
		for j := len(xs) - 2; j >= 0; j-- {
			b := xs[j]
			gap := day(a.End).Sub(day(b.End)).Hours() / 24
			if gap > 350 && gap < 380 && b.Value > 0 {
				if r := a.Value / b.Value; r > 0.8 && r < 1.25 {
					y.ShareComparison = &model.ShareComparison{Current: a.Value, Prior: b.Value, CurrentEnd: end, PriorEnd: b.End, Basis: cand.basis}
				}
				break
			}
		}
		if y.ShareComparison != nil {
			break
		}
	}
	return &y, nil
}

func isShareField(t string) bool {
	return t == "DilutedAverageShares" || t == "BasicAverageShares" || t == "OrdinarySharesNumber" || t == "ShareIssued"
}

func firstVal(vals ...*float64) *float64 {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

// Yahoo reports cash outflows as non-positive numbers; positive values indicate an inconsistent sign.
func outflow(p *float64) *float64 {
	if p == nil || *p > 0 {
		return nil
	}
	return model.F(math.Abs(*p))
}

func inflow(p *float64) *float64 {
	if p == nil || *p < 0 {
		return nil
	}
	return model.F(*p)
}

func cmpStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
